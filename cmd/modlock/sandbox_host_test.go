package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aperturerobotics/cli"
	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/server"
	"github.com/paralin/modlock/project"
)

// sandboxHostMod keeps a count in a record, reads a service fixture and keeps
// a setting, logging each.
const sandboxHostMod = `import { callServiceLater, command, log, persist } from 'modlock'

command('count', (player) => {
  persist.update(player, 'stats', { wins: { add: 1 } }, { key: String(Date.now()) }, (record, error) => {
    log('v1 wins ' + String(record ? record.wins : error))
  })
})
command('read', () => {
  callServiceLater('example.drills.v1', 'read', new Uint8Array(), (reply) => {
    log('read ' + String.fromCharCode(...(reply ?? [])))
  })
})
command('fast', (player) => {
  player.setSetting('pace', 'fast')
})
command('pace', (player) => {
  log('pace ' + String(player.setting('pace')))
})
`

// sandboxHostManifest is the manifest of sandboxHostMod.
const sandboxHostManifest = `{"slug":"drills","name":"Drills","version":"0.1.0","language":"LANGUAGE_TYPESCRIPT",` +
	`"services":[{"name":"persist"},{"name":"example.drills.v1"}],` +
	`"persist":[{"name":"stats","writers":"WRITERS_SERVERS","fields":{"wins":{"kind":"KIND_COUNT"}}}],` +
	`"settings":[{"key":"pace","label":"Pace","kind":"KIND_CHOICE",` +
	`"choices":[{"value":"slow","label":"Slow"},{"value":"fast","label":"Fast"}]}]}`

// TestSandboxHostNeedsAHost starts nothing without a host for this system.
func TestSandboxHostNeedsAHost(t *testing.T) {
	t.Setenv("MODLOCK_HOST", filepath.Join(t.TempDir(), "missing"))
	keepConfig(t)
	mod := t.TempDir()
	writeTestFile(t, filepath.Join(mod, project.ManifestFile), `{"slug":"drills"}`)
	running, err := startSandboxHost(t, &output.Printer{Version: "dev", Brief: true}, mod)
	if err == nil || running != nil {
		t.Fatalf("a missing host started %v, %v", running, err)
	}
}

// TestSandboxHost runs a mod in the modlock-host MODLOCK_HOST names, as play
// and dev do with --sandbox-host: a fixture answers its service, a rebuilt mod
// replaces it, and its records and settings keep across a restart.
func TestSandboxHost(t *testing.T) {
	// Its services answer, and its setting changes.
	if os.Getenv("MODLOCK_HOST") == "" {
		t.Skip("set MODLOCK_HOST to a modlock-host built for this system")
	}
	played := newSandboxHostProject(t)
	played.start(t)
	played.until(t, "joined")
	played.send(t, "/count")
	played.until(t, "v1 wins 1")
	played.send(t, "/read")
	played.until(t, `read {"key":"slide"}`)
	played.send(t, "/fast")
	played.send(t, "/pace")
	played.until(t, "pace fast")

	// A rebuilt mod replaces the running one.
	writeTestFile(t, filepath.Join(played.project.Dir, "main.ts"), strings.ReplaceAll(sandboxHostMod, "v1 wins", "v2 wins"))
	played.build(t)
	if err := played.running.Reload(t.Context(), played.project.Output()); err != nil {
		t.Fatal(err)
	}
	played.until(t, "started")
	played.send(t, "/count")
	played.until(t, "v2 wins 2")
	played.stop(t)

	// The next session reads what the first kept.
	played.start(t)
	played.until(t, "joined")
	played.send(t, "/pace")
	played.until(t, "pace fast")
	played.send(t, "/count")
	played.until(t, "v2 wins 3")
	played.stop(t)
}

// sandboxHostProject is a mod project that plays in modlock-host.
type sandboxHostProject struct {
	// project is the mod's source, which has been built.
	project *project.Project
	// out reports the session, and logs holds what the mod logged with the
	// host's own events.
	out  *output.Printer
	logs chan string
	// running is the session under way.
	running server.Server
}

// newSandboxHostProject builds sandboxHostMod and follows what it logs, with
// its settings away from the user's own.
func newSandboxHostProject(t *testing.T) *sandboxHostProject {
	// Build the project.
	t.Helper()
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, project.ManifestFile), sandboxHostManifest)
	writeTestFile(t, filepath.Join(dir, "main.ts"), sandboxHostMod)
	writeTestFile(t, filepath.Join(dir, "services", "example.drills.v1.json"), `{"read":{"key":"slide"}}`)
	opened, err := project.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	played := &sandboxHostProject{project: opened, logs: make(chan string, 256)}
	played.build(t)

	// Keep its settings in the test's own directory, and the game's files
	// where they are.
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CACHE_HOME", cache)
	keepConfig(t)

	// Follow what the mod logs.
	played.out = &output.Printer{Version: "dev", Brief: true}
	played.out.Tap(func(event *modcli.Event) {
		host := event.GetHost()
		switch {
		case host.GetLog() != nil:
			played.logs <- host.GetLog().GetText()
		case host.GetStarted() != nil:
			played.logs <- "started"
		case host.GetJoined() != nil:
			played.logs <- "joined"
		case host.GetFailed() != nil:
			played.logs <- "failed " + host.GetFailed().GetError()
		}
	})
	return played
}

// build builds the project as it is now.
func (p *sandboxHostProject) build(t *testing.T) {
	t.Helper()
	if err := p.project.Build(t.Context(), os.Stderr, project.Dev); err != nil {
		t.Fatal(err)
	}
}

// start starts a session of the built mod.
func (p *sandboxHostProject) start(t *testing.T) {
	t.Helper()
	running, err := startSandboxHost(t, p.out, p.project.Output())
	if err != nil {
		t.Fatal(err)
	}
	p.running = running
}

// send enters line as the player's command.
func (p *sandboxHostProject) send(t *testing.T, line string) {
	t.Helper()
	in := &modcli.Input{Body: &modcli.Input_Command{Command: line}}
	if note := p.running.Input(t.Context(), in); note != "" {
		t.Fatal(note)
	}
}

// until waits for the line want among the logs.
func (p *sandboxHostProject) until(t *testing.T, want string) {
	t.Helper()
	var seen []string
	limit := time.After(30 * time.Second)
	for {
		select {
		case line := <-p.logs:
			if line == want {
				return
			}
			seen = append(seen, line)
		case <-limit:
			t.Fatalf("no %q in %q", want, seen)
		}
	}
}

// stop ends the session, whose host must end cleanly.
func (p *sandboxHostProject) stop(t *testing.T) {
	t.Helper()
	p.running.Stop()
	if err := p.running.Wait(); err != nil {
		t.Fatalf("the host did not end cleanly: %v", err)
	}
}

// startSandboxHost starts the mod built at mod as play --sandbox-host does.
func startSandboxHost(t *testing.T, out *output.Printer, mod string) (running server.Server, err error) {
	app := &cli.App{Name: "modlock", Commands: []*cli.Command{{
		Name:  "play",
		Flags: slices.Clone(server.Flags),
		Action: func(c *cli.Context) error {
			options, optionsErr := server.ReadOptions(c)
			if optionsErr != nil {
				return optionsErr
			}
			running, err = server.Start(c.Context, out, options, []string{mod}, filepath.Join(t.TempDir(), "server.log"))
			return nil
		},
	}}}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := app.RunContext(ctx, []string{"modlock", "play", "--sandbox-host"}); err != nil {
		t.Fatal(err)
	}
	return running, err
}
