package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/output/outputtest"
	"github.com/paralin/modlock/cmd/modlock/internal/selfupdate"
	"github.com/pkg/errors"
)

// useVersion runs the test as the command line of version.
func useVersion(t *testing.T, version string) {
	before := Version
	Version = version
	t.Cleanup(func() { Version = before })
}

// TestUpdateChecksARelease says whether the release asked for is another one,
// to a person or a program, without installing it.
func TestUpdateChecksARelease(t *testing.T) {
	keepConfig(t)
	useVersion(t, "v0.1.0")
	if text := printed(t, "update", "--release", "v0.1.0"); !strings.Contains(text, "modlock v0.1.0 is the newest release") {
		t.Errorf("an update to this release printed %q", text)
	}
	if text := printed(t, "update", "--check", "--release", "v0.2.0"); !strings.Contains(text, "modlock v0.2.0 is out, and this is v0.1.0") {
		t.Errorf("a check printed %q", text)
	}
	if text := printed(t, "--json", "update", "--check", "--release", "v0.2.0"); text != `{"update":{"current":"v0.1.0","latest":"v0.2.0"}}`+"\n" {
		t.Errorf("a check for a program printed %q", text)
	}
	refused(t, `--release names "newest", which is not a release tag`, "update", "--release", "newest")
}

// TestUpdateFollowsAChannel keeps the channel asked for, once, and leaves it
// alone for a check or a name modlock does not know.
func TestUpdateFollowsAChannel(t *testing.T) {
	// The build asked for is the running one, so nothing is installed.
	keepConfig(t)
	useVersion(t, "master-0123456789ab")
	update := []string{"update", "--release", Version, "--channel"}
	kept := func() string {
		t.Helper()
		config, _, err := readConfig()
		if err != nil {
			t.Fatal(err)
		}
		return config.GetChannel()
	}

	// A check follows nothing, and an unknown channel is refused.
	if text := printed(t, append(update, "master", "--check")...); !strings.Contains(text, "is the newest build of master") || kept() != "" {
		t.Errorf("a check printed %q and kept %q", text, kept())
	}
	refused(t, "--channel: ", append(update, "beta")...)

	// An update follows master, and says so once.
	const follows = "modlock update follows master from now on\n"
	if text := printed(t, append(update, "master")...); !strings.HasPrefix(text, follows) || kept() != "master" {
		t.Errorf("an update printed %q and kept %q", text, kept())
	}
	if text := printed(t, append(update, "master")...); strings.Contains(text, "follows") {
		t.Errorf("the same channel printed %q", text)
	}
}

// TestUpdateChannel follows stable unless the settings name a channel modlock
// knows.
func TestUpdateChannel(t *testing.T) {
	for name, want := range map[string]selfupdate.Channel{
		"": selfupdate.Stable, "beta": selfupdate.Stable, "stable": selfupdate.Stable, "master": selfupdate.Master,
	} {
		if got := updateChannel(&modcli.Config{Channel: name}); got != want {
			t.Errorf("the settings' %q follows %s, want %s", name, got, want)
		}
	}
}

// TestExplainInstall says how to update a file this account cannot replace,
// and passes on any other failure.
func TestExplainInstall(t *testing.T) {
	denied := &fs.PathError{Op: "rename", Path: "modlock", Err: fs.ErrPermission}
	if err := explainInstall(denied, "modlock"); !errors.Is(err, fs.ErrPermission) || !strings.Contains(err.Error(), "modlock cannot replace modlock; run ") {
		t.Errorf("a file that cannot be replaced says %v", err)
	}
	other := errors.New("no network")
	if err := explainInstall(other, "modlock"); err != other {
		t.Errorf("another failure became %v", err)
	}
}

// TestCheckForUpdate tells a program about the release the last check found,
// unless something turns the check off.
func TestCheckForUpdate(t *testing.T) {
	// The last check found a newer release a moment ago, so this one asks
	// nobody.
	keepConfig(t)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("LocalAppData", t.TempDir())
	t.Setenv("CI", "")
	t.Setenv("MODLOCK_NO_UPDATE_CHECK", "")
	useVersion(t, "v0.1.0")
	selfupdate.Remember(selfupdate.Stable, "v0.2.0")
	check := func(command string) string {
		text, _ := outputtest.Capture(t, func() (string, error) {
			checkForUpdate(t.Context(), &output.Printer{Version: Version, JSON: true}, command)
			return "", nil
		})
		return text
	}
	if text := check("dev"); !strings.Contains(text, `"latest":"v0.2.0"`) {
		t.Errorf("a check printed %q", text)
	}

	// Some commands, a variable and the settings each turn it off.
	for _, command := range []string{"update", "upgrade", "config", "daemon", "mcp"} {
		if text := check(command); text != "" {
			t.Errorf("modlock %s checked and printed %q", command, text)
		}
	}
	for _, name := range []string{"CI", "MODLOCK_NO_UPDATE_CHECK"} {
		t.Setenv(name, "1")
		if text := check("dev"); text != "" {
			t.Errorf("with %s set, a check printed %q", name, text)
		}
		t.Setenv(name, "")
	}
	printed(t, "config", "set", "update-check", "off")
	t.Setenv("MODLOCK_NO_UPDATE_CHECK", "")
	if text := check("dev"); text != "" {
		t.Errorf("with the setting off, a check printed %q", text)
	}
}

// TestUpdatable replaces the file this command line runs from.
func TestUpdatable(t *testing.T) {
	want, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if want, err = filepath.EvalSymlinks(want); err != nil {
		t.Fatal(err)
	}
	if exe, err := updatable("v0.2.0"); err != nil || exe != want {
		t.Errorf("an update replaces %q, %v, want %q", exe, err, want)
	}
}
