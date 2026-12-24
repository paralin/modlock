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
	if os.Getenv("MODLOCK_HOST") == "" {
		t.Skip("set MODLOCK_HOST to a modlock-host built for this system")
	}

	// Build the project, then keep its settings away from the user's own.
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, project.ManifestFile), sandboxHostManifest)
	writeTestFile(t, filepath.Join(dir, "main.ts"), sandboxHostMod)
	writeTestFile(t, filepath.Join(dir, "services", "example.drills.v1.json"), `{"read":{"key":"slide"}}`)
	opened, err := project.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	build := func() {
		t.Helper()
		if err := opened.Build(t.Context(), os.Stderr, project.Dev); err != nil {
			t.Fatal(err)
		}
	}
	build()
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CACHE_HOME", cache)
	keepConfig(t)

	// Follow what the mod logs.
	logs := make(chan string, 256)
	out := &output.Printer{Version: "dev", Brief: true}
	out.Tap(func(event *modcli.Event) {
		host := event.GetHost()
		switch {
		case host.GetLog() != nil:
			logs <- host.GetLog().GetText()
		case host.GetStarted() != nil:
			logs <- "started"
		case host.GetJoined() != nil:
			logs <- "joined"
		case host.GetFailed() != nil:
			logs <- "failed " + host.GetFailed().GetError()
		}
	})
	until := func(want string) {
		t.Helper()
		var seen []string
		limit := time.After(30 * time.Second)
		for {
			select {
			case line := <-logs:
				if line == want {
					return
				}
				seen = append(seen, line)
			case <-limit:
				t.Fatalf("no %q in %q", want, seen)
			}
		}
	}
	send := func(running server.Server, line string) {
		t.Helper()
		in := &modcli.Input{Body: &modcli.Input_Command{Command: line}}
		if note := running.Input(t.Context(), in); note != "" {
			t.Fatal(note)
		}
	}
	stop := func(running server.Server) {
		t.Helper()
		running.Stop()
		if err := running.Wait(); err != nil {
			t.Fatalf("the host did not end cleanly: %v", err)
		}
	}

	// Its services answer, and its setting changes.
	first, err := startSandboxHost(t, out, opened.Output())
	if err != nil {
		t.Fatal(err)
	}
	until("joined")
	send(first, "/count")
	until("v1 wins 1")
	send(first, "/read")
	until(`read {"key":"slide"}`)
	send(first, "/fast")
	send(first, "/pace")
	until("pace fast")

	// A rebuilt mod replaces the running one.
	writeTestFile(t, filepath.Join(dir, "main.ts"), strings.ReplaceAll(sandboxHostMod, "v1 wins", "v2 wins"))
	build()
	if err := first.Reload(t.Context(), opened.Output()); err != nil {
		t.Fatal(err)
	}
	until("started")
	send(first, "/count")
	until("v2 wins 2")
	stop(first)

	// The next session reads what the first kept.
	second, err := startSandboxHost(t, out, opened.Output())
	if err != nil {
		t.Fatal(err)
	}
	until("joined")
	send(second, "/pace")
	until("pace fast")
	send(second, "/count")
	until("v2 wins 3")
	stop(second)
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

// keepConfig gives the test a configuration directory of its own.
func keepConfig(t *testing.T) {
	config := t.TempDir()
	t.Setenv("HOME", config)
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("AppData", config)
}

// writeTestFile writes data to path, making its directory.
func writeTestFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}
