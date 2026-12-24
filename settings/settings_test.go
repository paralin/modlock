package settings

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/settings"
)

// TestValidate accepts declarations players can choose from and refuses the
// rest with the reason.
func TestValidate(t *testing.T) {
	layout := func() *settings.Setting {
		return &settings.Setting{
			Key:     "layout",
			Label:   "Layout",
			Kind:    settings.Setting_KIND_CHOICE,
			Choices: []*settings.SettingChoice{{Value: "corner"}, {Value: "center"}},
		}
	}
	for name, test := range map[string]struct {
		edit func(*settings.Setting)
		fail string
	}{
		"valid":       {func(*settings.Setting) {}, ""},
		"default":     {func(s *settings.Setting) { s.DefaultValue = "center" }, ""},
		"bad default": {func(s *settings.Setting) { s.DefaultValue = "top" }, "default"},
		"bad key":     {func(s *settings.Setting) { s.Key = "2d" }, "key"},
		"no label":    {func(s *settings.Setting) { s.Label = "" }, "label"},
		"no kind":     {func(s *settings.Setting) { s.Kind = settings.Setting_KIND_UNKNOWN }, "kind"},
		"twice":       {func(s *settings.Setting) { s.Choices[1].Value = "corner" }, "twice"},
		"bounds":      {func(s *settings.Setting) { s.Kind, s.Min, s.Max = settings.Setting_KIND_NUMBER, 2, 1 }, "min"},
	} {
		setting := layout()
		test.edit(setting)
		err := Validate(&wasm.Manifest{Settings: []*settings.Setting{setting}})
		if test.fail == "" && err != nil || test.fail != "" && (err == nil || !strings.Contains(err.Error(), test.fail)) {
			t.Errorf("%s: got %v, want %q", name, err, test.fail)
		}
	}
	if err := Validate(&wasm.Manifest{Settings: []*settings.Setting{layout(), layout()}}); err == nil {
		t.Error("accepted a setting declared twice")
	}
}

// TestNumbers takes a declared default as Go writes numbers, which an upload
// always could, and reads every value as the host does.
func TestNumbers(t *testing.T) {
	number := &settings.Setting{Key: "speed", Label: "Speed", Kind: settings.Setting_KIND_NUMBER, Min: 1, Max: 1e6}
	for _, c := range []struct{ value, starts string }{
		{"100000", "1e+05"}, {"250", "250"}, {"+5", "1"}, {"1_0", "1"}, {"0x1p4", "1"},
	} {
		number.DefaultValue = c.value
		if err := Validate(&wasm.Manifest{Settings: []*settings.Setting{number}}); err != nil {
			t.Errorf("default %q: %v", c.value, err)
		}
		if starts := Default(number); starts != c.starts {
			t.Errorf("default %q starts players at %q, want %q", c.value, starts, c.starts)
		}
	}
	if value, ok := Canonical(number, "+5"); ok {
		t.Errorf("took +5 as %q while the mod runs", value)
	}
}

// TestFile keeps values across opens.
func TestFile(t *testing.T) {
	// Store two values in turn.
	path := filepath.Join(t.TempDir(), "settings.json")
	file, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"corner", "center"} {
		if err := file.Store("hud", 7, "layout", value); err != nil {
			t.Fatal(err)
		}
	}

	// A new open reads the last value, for that player only.
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if value, ok := reopened.Value("hud", 7, "layout"); value != "center" || !ok {
		t.Fatalf("got %q, %v; want center", value, ok)
	}
	if _, ok := reopened.Value("hud", 8, "layout"); ok {
		t.Fatal("another player read the value")
	}
}

// TestOpenUnreadable keeps the bytes of a file it cannot use. A file that does
// not decode moves aside under a free name and saving goes on; one that cannot
// be read stays, and values stay in memory.
func TestOpenUnreadable(t *testing.T) {
	// Cut one file off, save over its name, and cut that one off too.
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	for _, text := range []string{"{\"values\": [{", "cut off again"} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		file, err := Open(path)
		if err == nil || !strings.Contains(err.Error(), ".unreadable") {
			t.Fatalf("Open = %v, want the name the file moved to", err)
		}
		if err := file.Store("hud", 7, "layout", "center"); err != nil {
			t.Fatal(err)
		}
	}

	// Both keep their bytes, and the last value saved.
	for name, want := range map[string]string{"settings.json.unreadable": "{\"values\": [{", "settings.json.unreadable.2": "cut off again"} {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(data) != want {
			t.Errorf("%s = %q, %v; want %q", name, data, err, want)
		}
	}
	if file, err := Open(path); err != nil {
		t.Error(err)
	} else if value, _ := file.Value("hud", 7, "layout"); value != "center" {
		t.Errorf("saved %q, want center", value)
	}

	// A directory under the file's name never reads as a file.
	held := filepath.Join(dir, "held.json")
	if err := os.Mkdir(held, 0o755); err != nil {
		t.Fatal(err)
	}
	file, err := Open(held)
	if err == nil {
		t.Fatal("opened a directory")
	}
	if err := file.Store("hud", 7, "layout", "center"); err != nil {
		t.Fatal(err)
	}
	if value, _ := file.Value("hud", 7, "layout"); value != "center" {
		t.Errorf("kept %q in memory, want center", value)
	}
	if info, err := os.Stat(held); err != nil || !info.IsDir() {
		t.Errorf("the unreadable path changed: %v, %v", info, err)
	}
}

// TestOpenUnmovable never replaces a file that neither decodes nor moves.
func TestOpenUnmovable(t *testing.T) {
	// Skip where a read-only directory still lets its files move.
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only directory lets its files move here")
	}

	// Open a file in a directory that lets no file be renamed.
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte("cut off"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	file, openErr := Open(path)
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if openErr == nil {
		t.Fatal("opened a file that does not decode")
	}

	// A save after the directory opens up still leaves the file alone.
	if err := file.Store("hud", 7, "layout", "center"); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "cut off" {
		t.Errorf("file = %q, %v; want its old bytes", data, err)
	}
}

// TestCanonical accepts each kind's values in their canonical text and starts
// a player on the declared default or the kind's own.
func TestCanonical(t *testing.T) {
	// Name one setting of each kind.
	choice := &settings.Setting{Kind: settings.Setting_KIND_CHOICE, Choices: []*settings.SettingChoice{{Value: "corner"}, {Value: "center"}}}
	toggle := &settings.Setting{Kind: settings.Setting_KIND_SWITCH, DefaultValue: "true"}
	number := &settings.Setting{Kind: settings.Setting_KIND_NUMBER, Min: 0.5, Max: 2, Step: 0.1}

	// Check values, and that a refused number reads as no text.
	for _, test := range []struct {
		setting     *settings.Setting
		value, want string
		ok          bool
	}{
		{choice, "center", "center", true},
		{choice, "top", "top", false},
		{toggle, "false", "false", true},
		{toggle, "1", "1", false},
		{number, "0.70", "0.7", true},
		{number, "2e0", "2", true},
		{number, "0.75", "", false},
		{number, "2.1", "", false},
		{number, "NaN", "", false},
		{&settings.Setting{}, "a", "", false},
	} {
		if got, ok := Canonical(test.setting, test.value); got != test.want || ok != test.ok {
			t.Errorf("Canonical(%s, %q) = %q, %v, want %q, %v", test.setting.GetKind(), test.value, got, ok, test.want, test.ok)
		}
	}

	// Check the value each starts with.
	for _, test := range []struct {
		setting *settings.Setting
		want    string
	}{{choice, "corner"}, {toggle, "true"}, {number, "0.5"}, {&settings.Setting{}, ""}} {
		if got := Default(test.setting); got != test.want {
			t.Errorf("Default(%s) = %q, want %q", test.setting.GetKind(), got, test.want)
		}
	}
}
