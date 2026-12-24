package devtools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/mcp"
	"github.com/paralin/modlock/sandbox"
	"github.com/paralin/modlock/source2/vconsole"
	"github.com/paralin/modlock/source2/vconsole/vconsoletest"
)

// modSource is a mod that answers a command, a press, a change and a line at
// its console.
const modSource = `package main

import (
	"github.com/paralin/modlock/mod"
	"github.com/paralin/modlock/mod/ui"
)

func init() {
	mod.OnPlayerJoin(func(joined *mod.PlayerJoinedEvent) {
		mod.Log("GREETING")
		ui.Show(mod.PlayerOf(joined.GetConnection().GetPlayer()), ui.Panel{Children: ui.Nodes{
			ui.Button{OnPress: func(mod.Player) { mod.Log("pressed") }, Children: ui.Text("Go")},
			ui.Toggle{Text: "Fast", OnChange: func(_ mod.Player, on bool) { mod.Log("fast ", on) }},
		}})
	})
	mod.Command("hello", func(p mod.Player, _ string) { _ = p.Chat("Hello!") })
	mod.Serve("console", func(_ string, payload []byte) ([]byte, error) {
		return append([]byte("ran "), payload...), nil
	})
}

func main() {}
`

// newProject writes a Go mod project that builds against this checkout.
func newProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	module, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	sums, err := os.ReadFile(filepath.Join(root, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	module = bytes.Replace(module, []byte("module github.com/paralin/modlock"), []byte("module testmod"), 1)
	module = append(module, "\nrequire github.com/paralin/modlock v0.0.0\n\nreplace github.com/paralin/modlock => "+strconv.Quote(root)+"\n"...)
	for name, data := range map[string][]byte{
		"go.mod":   module,
		"go.sum":   sums,
		"mod.json": []byte(`{"slug": "testmod", "name": "Test", "version": "0.1.0", "language": "LANGUAGE_GO"}`),
		"main.go":  []byte(strings.Replace(modSource, "GREETING", "first build", 1)),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// boxServer is a sandbox that takes the player's input.
type boxServer struct{ *sandbox.Sandbox }

// Input passes in to the mods.
func (s boxServer) Input(ctx context.Context, in *modcli.Input) string {
	var took bool
	var err error
	switch body := in.GetBody().(type) {
	case *modcli.Input_Command:
		took, err = s.Command(ctx, strings.TrimPrefix(body.Command, "/"))
	case *modcli.Input_Press:
		took, err = s.Press(ctx, body.Press.GetMod(), 0, body.Press.GetNode(), body.Press.GetAction(), body.Press.GetPayload())
	case *modcli.Input_Change:
		took, err = s.Sandbox.Input(ctx, body.Change.GetMod(), body.Change.GetEvent())
	}
	if err != nil {
		return err.Error()
	}
	if !took {
		return "no mod took it"
	}
	return ""
}

// gameStarter starts stand-in games, and keeps the options of each.
type gameStarter struct {
	t       *testing.T
	game    *vconsoletest.Game
	options []string
}

// LaunchDeadlock serves a new game on the port its options name.
func (s *gameStarter) LaunchDeadlock(_ context.Context, options ...string) error {
	s.options = options
	listener, err := net.Listen("tcp", "127.0.0.1:"+options[slices.Index(options, "-vconport")+1])
	if err != nil {
		return err
	}
	s.game = &vconsoletest.Game{}
	s.game.Serve(s.t, listener)
	return nil
}

// newTools returns the tools on a server, running mods in the sandbox at an
// address a client could join, and what launches their client.
func newTools(t *testing.T, project string) (*mcp.Server, *Tools, *gameStarter) {
	starter := &gameStarter{t: t}
	tools := New(Config{
		Project: project,
		Port:    27067,
		Start: func(ctx context.Context, start Start) (*Started, error) {
			started := &Started{Address: "127.0.0.1:" + strconv.Itoa(int(start.Port))}
			if start.Sandbox {
				started = &Started{Sandbox: "asked for"}
			}
			started.Server = boxServer{sandbox.Start(ctx, sandbox.Config{Mods: []string{start.Build}, Args: start.Args, Events: start.Events})}
			return started, nil
		},
		Starter: func() (vconsole.Starter, error) { return starter, nil },
	})
	server := mcp.NewServer("modlock", "test", Instructions)
	tools.Register(server)
	return server, tools, starter
}

// caller calls a tool over a transport and returns its answer.
type caller func(name, arguments string) answer

// answer is a tools/call response.
type answer struct {
	Result struct {
		Content []mcp.Content
		IsError bool
	}
	Error *struct{ Message string }
}

// text returns the answer's texts, one per line.
func (a *answer) text() string {
	if a.Error != nil {
		return a.Error.Message
	}
	var texts []string
	for _, content := range a.Result.Content {
		if content.Type == "text" {
			texts = append(texts, content.Text)
		}
	}
	return strings.Join(texts, "\n")
}

// overStdio calls the tools of server on pipes.
func overStdio(t *testing.T, server *mcp.Server) caller {
	fromClient, toServer := io.Pipe()
	fromServer, toClient := io.Pipe()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_ = server.ServeStdio(context.Background(), fromClient, toClient)
	}()
	t.Cleanup(func() {
		_ = toServer.Close()
		<-ended
	})
	lines := bufio.NewReader(fromServer)
	return func(name, arguments string) answer {
		t.Helper()
		if _, err := io.WriteString(toServer, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+name+`","arguments":`+arguments+"}}\n"); err != nil {
			t.Fatal(err)
		}
		line, err := lines.ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		return parse(t, line)
	}
}

// overHTTP calls the tools of server at a loopback address, in the stateless
// revision.
func overHTTP(t *testing.T, server *mcp.Server) caller {
	listening := httptest.NewServer(server.Handler())
	t.Cleanup(listening.Close)
	return func(name, arguments string) answer {
		t.Helper()
		request, err := http.NewRequestWithContext(t.Context(), "POST", listening.URL+mcp.Endpoint, strings.NewReader(
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"`+mcp.Modern+`"},"name":"`+name+`","arguments":`+arguments+`}}`))
		if err != nil {
			t.Fatal(err)
		}
		for name, value := range map[string]string{
			"Content-Type": "application/json", "MCP-Protocol-Version": mcp.Modern, "Mcp-Method": "tools/call", "Mcp-Name": name,
		} {
			request.Header.Set(name, value)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return parse(t, data)
	}
}

// parse reads one response.
func parse(t *testing.T, data []byte) answer {
	t.Helper()
	var read answer
	if err := json.Unmarshal(data, &read); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	return read
}

// TestTools works on a mod through the tools as an assistant does, over each
// transport.
func TestTools(t *testing.T) {
	for name, transport := range map[string]func(*testing.T, *mcp.Server) caller{"stdio": overStdio, "http": overHTTP} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			project := newProject(t)
			server, tools, starter := newTools(t, project)
			t.Cleanup(tools.Close)
			call := transport(t, server)

			// expect calls a tool that must succeed, or fail when failing is
			// set, with a result that holds want.
			expect := func(failing bool, name, arguments, want string) string {
				t.Helper()
				got := call(name, arguments)
				if text := got.text(); got.Result.IsError != failing || got.Error != nil || !strings.Contains(text, want) {
					t.Fatalf("%s %s: failed %v, got %s, want it to hold %s", name, arguments, got.Result.IsError, text, want)
				}
				return got.text()
			}
			testServerTools(t, expect)
			if name == "stdio" {
				testReload(t, expect, project)
			}
			testClientTools(t, call, expect, starter)

			// Closing the tools gives the second client back its settings, and
			// leaves it running.
			expect(false, "client_launch", `{"join":false}`, `"connected":true`)
			if slices.Contains(starter.options, "+connect") {
				t.Errorf("a client told not to join launched with %q", starter.options)
			}
			expect(false, "client_console", `{"commands":"sv_cheats 1"}`, "")
			tools.Close()
			if got := starter.game.Var("sv_cheats"); got != "false" {
				t.Errorf("sv_cheats is %s after the tools closed", got)
			}
			if slices.Contains(starter.game.Commands(), "quit") {
				t.Error("closing the tools quit the game")
			}
			expect(true, "mod_eval", `{"code":"1"}`, "the dev server has stopped")
		})
	}
}

// expecter calls a tool and checks its answer.
type expecter func(failing bool, name, arguments, want string) string

// testServerTools starts a mod and acts in it.
func testServerTools(t *testing.T, expect expecter) {
	// Nothing runs yet.
	expect(false, "status", `{}`, `"server":{"state":"none"}`)
	for _, name := range []string{"mod_reload", "sandbox_input"} {
		expect(true, name, `{}`, "no dev server is running")
	}
	expect(true, "mod_build", `{"project":"missing"}`, "mod.json")
	expect(false, "dev_stop", `{}`, "no dev server was running")

	// Start the mod, once.
	expect(false, "dev_start", `{}`, `"mods":{"testmod":"running"}`)
	expect(true, "dev_start", `{}`, "already running")
	expect(false, "mod_log", `{"kinds":["log"],"wait_seconds":10}`, "log [testmod] first build")

	// Act as the player, with the ids the interface shows.
	expect(false, "sandbox_input", `{"command":"/hello"}`, "sent")
	expect(false, "mod_log", `{"kinds":["message"],"wait_seconds":10}`, "chat to slot 0: Hello!")
	expect(true, "sandbox_input", `{"command":"/nope"}`, "no mod took it")
	expect(true, "sandbox_input", `{"command":"/hello","press":{"node":"a"}}`, "exactly one")
	shown := expect(false, "status", `{"interface":true}`, `"kind":"button"`)
	id := func(kind string) string {
		t.Helper()
		var status struct {
			Interface map[string][]struct{ ID, Kind string }
		}
		if err := json.Unmarshal([]byte(shown), &status); err != nil {
			t.Fatal(err)
		}
		for _, node := range status.Interface["testmod"] {
			if node.Kind == kind {
				return node.ID
			}
		}
		t.Fatalf("no %s in %s", kind, shown)
		return ""
	}
	expect(false, "sandbox_input", `{"press":{"node":"`+id("button")+`"}}`, "sent")
	expect(false, "mod_log", `{"contains":"PRESSED","wait_seconds":10}`, "pressed")
	expect(false, "sandbox_input", `{"change":{"node":"`+id("input")+`","on":true}}`, "sent")
	expect(false, "mod_log", `{"contains":"fast true","wait_seconds":10}`, "fast true")
	expect(false, "mod_eval", `{"code":" 1 + 1 "}`, "ran 1 + 1")
	expect(true, "mod_eval", `{"code":"1","mod":"other"}`, "no running mod is named other")
	expect(false, "mod_log", `{"limit":1}`, "older lines left out")
	expect(false, "mod_log", `{"contains":"never logged"}`, "no such lines")
}

// testReload breaks the running mod and fixes it. Its builds take most of the
// test's time, so one transport is enough.
func testReload(t *testing.T, expect expecter, project string) {
	// A build that fails names the line, and leaves the mod running.
	source := filepath.Join(project, "main.go")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(source, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(strings.Replace(modSource, "GREETING", `" + missing + "`, 1))
	expect(true, "mod_reload", `{}`, `"line":10`)
	expect(false, "mod_eval", `{"code":"2"}`, "ran 2")

	// The fix reloads, and only its lines follow the sequence it names.
	write(strings.Replace(modSource, "GREETING", "second build", 1))
	reloaded := expect(false, "mod_reload", `{}`, "testmod reloaded")
	after := regexp.MustCompile(`\d+$`).FindString(reloaded)
	log := expect(false, "mod_log", `{"after":`+after+`,"kinds":["log"],"wait_seconds":10}`, "second build")
	if strings.Contains(log, "first build") {
		t.Errorf("the log after the reload holds %s", log)
	}
}

// testClientTools launches a client into the running server, and drives it.
func testClientTools(t *testing.T, call caller, expect expecter, starter *gameStarter) {
	// Launch it, once, insecure and into the server.
	expect(true, "client_console", `{"commands":"status"}`, "no client is connected")
	expect(false, "client_launch", `{}`, `"connected":true`)
	if !slices.Contains(starter.options, "-insecure") || !slices.Equal(starter.options[len(starter.options)-2:], []string{"+connect", "127.0.0.1:27067"}) {
		t.Errorf("launched with %q", starter.options)
	}
	expect(true, "client_launch", `{}`, "already connected")

	// Run commands and read the log.
	expect(false, "client_console", `{"commands":"sv_cheats 1; nope"}`, "the game has no command nope")
	expect(true, "client_console", `{"commands":"quit"}`, "quit")
	starter.game.Print("Panorama", vconsole.SeverityWarning, "a script broke")
	expect(false, "client_log", `{"channel":"panorama","min_severity":"warning","wait_seconds":10}`, "warning [Panorama] a script broke")
	expect(true, "client_log", `{"min_severity":"bad"}`, "must be one of")

	// Read and set variables.
	expect(true, "client_cvars", `{}`, "give search")
	expect(false, "client_cvars", `{"search":"cheats"}`, `"name":"sv_cheats"`)
	expect(false, "client_cvars", `{"names":["sv_cheats","quit"],"set":{"r_drawpanorama":"0"}}`, `"unknown":["quit"],"values":{"r_drawpanorama":"0","sv_cheats":"1"}`)
	expect(false, "status", `{}`, `"r_drawpanorama":"true"`)

	// Move the camera and take pictures, returned and saved.
	expect(false, "client_camera", `{"position":[100,200,300],"angles":[10,20,0]}`, `"angles":[10,20,0]`)
	expect(true, "client_camera", `{"position":[100,200]}`, "position takes 3 items")
	picture := call("client_screenshot", `{}`)
	if content := picture.Result.Content; len(content) != 2 || content[1].MimeType != "image/jpeg" || !bytes.HasPrefix(content[1].Data, []byte{0xff, 0xd8}) {
		t.Errorf("the picture came as %s", picture.text())
	}
	path := filepath.Join(t.TempDir(), "shot.png")
	quoted, _ := json.Marshal(path)
	expect(false, "client_screenshot", `{"path":`+string(quoted)+`,"frames":0}`, "saved 32x18")
	if data, err := os.ReadFile(path); err != nil || !bytes.HasPrefix(data, []byte("\x89PNG")) {
		t.Errorf("the saved picture: %v", err)
	}

	// Connecting again gives the client its settings back first.
	expect(false, "client_attach", `{}`, `"connected":true`)
	if got := starter.game.Var("sv_cheats") + starter.game.Var("r_drawpanorama"); got != "falsetrue" {
		t.Errorf("after connecting again the variables hold %s", got)
	}
	expect(false, "client_console", `{"commands":"sv_cheats 1"}`, "")
	expect(false, "client_restore_cvars", `{}`, `"sv_cheats"`)
	if got := starter.game.Var("sv_cheats"); got != "false" {
		t.Errorf("sv_cheats is %s after restoring", got)
	}

	// Quit it.
	expect(false, "client_quit", `{}`, `"restored"`)
	expect(true, "client_quit", `{}`, "no client is connected")
}
