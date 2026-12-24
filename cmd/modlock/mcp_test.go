package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/mcp"
)

// startMCP runs modlock mcp with args until the test ends. It returns the
// program's standard input and output, and its standard error.
func startMCP(t *testing.T, args ...string) (in io.WriteCloser, out, errs *bufio.Reader) {
	// Give the command pipes in place of the test's own streams.
	t.Helper()
	streams := [3]*os.File{os.Stdin, os.Stdout, os.Stderr}
	var reads, writes [3]*os.File
	for i := range streams {
		var err error
		if reads[i], writes[i], err = os.Pipe(); err != nil {
			t.Fatal(err)
		}
	}
	os.Stdin, os.Stdout, os.Stderr = reads[0], writes[1], writes[2]

	// Run it, and end it before the streams return.
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() {
		app := &cli.App{Name: "modlock", Commands: []*cli.Command{mcpCommand()}}
		ended <- app.RunContext(ctx, append([]string{"modlock", "mcp"}, args...))
	}()
	t.Cleanup(func() {
		cancel()
		_ = writes[0].Close()
		if err := <-ended; err != nil {
			t.Error(err)
		}
		os.Stdin, os.Stdout, os.Stderr = streams[0], streams[1], streams[2]
		for i := range streams {
			_ = reads[i].Close()
			_ = writes[i].Close()
		}
	})
	return writes[0], bufio.NewReader(reads[1]), bufio.NewReader(reads[2])
}

// toolNames are the tools an assistant finds.
var toolNames = []string{
	"client_attach", "client_camera", "client_console", "client_cvars", "client_launch", "client_log",
	"client_quit", "client_restore_cvars", "client_screenshot", "dev_start", "dev_stop", "kv3_read",
	"mod_build", "mod_eval", "mod_log", "mod_reload", "panorama_decompile", "sandbox_input", "status",
	"studio_render", "vpk_list",
}

// checkTools fails the test unless a tools/list answer lists toolNames, each
// described.
func checkTools(t *testing.T, answer []byte) {
	t.Helper()
	var listed struct {
		Result struct {
			Tools []struct{ Name, Title, Description string }
		}
	}
	if err := json.Unmarshal(answer, &listed); err != nil {
		t.Fatalf("%v: %s", err, answer)
	}
	var names []string
	for _, tool := range listed.Result.Tools {
		names = append(names, tool.Name)
		if tool.Title == "" || tool.Description == "" {
			t.Errorf("%s has no title or description", tool.Name)
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, toolNames) {
		t.Errorf("got the tools %q, want %q", names, toolNames)
	}
}

// TestMCPStdio starts a session as an assistant does. Standard output carries
// the answers alone, one per line.
func TestMCPStdio(t *testing.T) {
	in, out, _ := startMCP(t, t.TempDir())
	ask := func(message string) []byte {
		t.Helper()
		if _, err := io.WriteString(in, message+"\n"); err != nil {
			t.Fatal(err)
		}
		line, err := out.ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		return line
	}
	if got := ask(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`); !strings.Contains(string(got), `"name":"modlock"`) {
		t.Errorf("initialize answered %s", got)
	}
	checkTools(t, ask(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	if got := ask(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"dev_start","arguments":{}}}`); !strings.Contains(string(got), "mod.json") || !strings.Contains(string(got), `"isError":true`) {
		t.Errorf("dev_start outside a project answered %s", got)
	}
}

// TestMCPHTTP serves the same tools at the address it prints, and refuses a
// web page.
func TestMCPHTTP(t *testing.T) {
	// Find the server.
	_, _, errs := startMCP(t, "--http", "127.0.0.1:0")
	line, err := errs.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	_, url, ok := strings.Cut(strings.TrimSpace(line), "serving MCP at ")
	if !ok || !strings.HasSuffix(url, mcp.Endpoint) {
		t.Fatalf("the server printed %q", line)
	}

	// Ask from a program, then from a page.
	for _, origin := range []string{"", "https://evil.example"} {
		request, err := http.NewRequestWithContext(t.Context(), "POST", url, strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		if origin != "" {
			request.Header.Set("Origin", origin)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		answer, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if origin != "" {
			if response.StatusCode != http.StatusForbidden {
				t.Errorf("a page got status %d: %s", response.StatusCode, answer)
			}
			continue
		}
		checkTools(t, answer)
	}
}
