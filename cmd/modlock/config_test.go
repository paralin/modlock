package main

import (
	"os"
	"strings"
	"testing"

	modcli "github.com/paralin/modlock/cli"
)

// TestConfigKeepsSettings lists every setting, changes one at a time and keeps
// it in the file the list names.
func TestConfigKeepsSettings(t *testing.T) {
	// A new account has the defaults and no file.
	keepConfig(t)
	path, err := configFile()
	if err != nil {
		t.Fatal(err)
	}
	list := printed(t, "config")
	for _, want := range []string{"update-check on ", "editor-offer on ", "channel      stable ", path} {
		if !strings.Contains(list, want) {
			t.Errorf("the settings lack %q:\n%s", want, list)
		}
	}

	// Change each setting, in any of the words a switch takes.
	for _, change := range [][3]string{
		{"update-check", "No", "off"}, {"update-check", "1", "on"}, {"editor-offer", "FALSE", "off"}, {"channel", "master", "master"},
	} {
		want := change[0] + " is " + change[2] + "\n"
		if text := printed(t, "config", "set", change[0], change[1]); text != want {
			t.Errorf("config set %s %s printed %q, want %q", change[0], change[1], text, want)
		}
	}
	config, _, err := readConfig()
	if want := (&modcli.Config{EditorOffered: true, Channel: "master"}); err != nil || !config.EqualVT(want) {
		t.Errorf("the file holds %v, %v, want %v", config, err, want)
	}
}

// TestConfigRefusals names a setting or a value modlock does not know, and a
// file it cannot read, and saves nothing.
func TestConfigRefusals(t *testing.T) {
	// Nothing is saved for a bad request.
	keepConfig(t)
	refused(t, "name a setting and its value", "config", "set", "channel")
	refused(t, `modlock has no setting "nosuch"`, "config", "set", "nosuch", "on")
	refused(t, `update-check: "maybe" is neither on nor off`, "config", "set", "update-check", "maybe")
	refused(t, `channel: "beta" is not a channel`, "config", "set", "channel", "beta")
	path, err := configFile()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("a refused setting was saved: %v", err)
	}

	// A broken file is named, and kept for the person to correct.
	writeTestFile(t, path, "{broken")
	refused(t, path+" is not valid; correct or delete it", "config")
	refused(t, path+" is not valid", "config", "set", "channel", "master")
	if data, err := os.ReadFile(path); err != nil || string(data) != "{broken" {
		t.Errorf("the broken file became %q, %v", data, err)
	}
}
