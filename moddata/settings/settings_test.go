package settings

import (
	"fmt"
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
		"step":        {func(s *settings.Setting) { s.Kind, s.Max, s.Step = settings.Setting_KIND_NUMBER, 1, -1 }, "step"},
		"switch":      {func(s *settings.Setting) { s.Kind = settings.Setting_KIND_SWITCH }, ""},
		"no choices":  {func(s *settings.Setting) { s.Choices = nil }, "1 to 64 choices"},
		"many choices": {func(s *settings.Setting) {
			for i := range choiceLimit {
				s.Choices = append(s.Choices, &settings.SettingChoice{Value: fmt.Sprint(i)})
			}
		}, "1 to 64 choices"},
		"long choice label": {func(s *settings.Setting) { s.Choices[0].Label = strings.Repeat("a", labelLimit+1) }, "short label"},
		"choice words":      {func(s *settings.Setting) { s.Choices[0].Value = "top left" }, "short word"},
	} {
		setting := layout()
		test.edit(setting)
		err := Validate(&wasm.Manifest{Settings: []*settings.Setting{setting}})
		if test.fail == "" && err != nil || test.fail != "" && (err == nil || !strings.Contains(err.Error(), test.fail)) {
			t.Errorf("%s: got %v, want %q", name, err, test.fail)
		}
	}

	// A manifest names each setting once and bounds how many it declares.
	if err := Validate(&wasm.Manifest{Settings: []*settings.Setting{layout(), layout()}}); err == nil {
		t.Error("accepted a setting declared twice")
	}
	many := &wasm.Manifest{}
	for i := range limit + 1 {
		setting := layout()
		setting.Key = fmt.Sprint("layout", i)
		many.Settings = append(many.Settings, setting)
	}
	if err := Validate(many); err == nil || !strings.Contains(err.Error(), "more than 32 settings") {
		t.Errorf("%d settings: got %v", limit+1, err)
	}
}

// TestCanonical checks which values each kind of setting accepts, and the text
// it holds them as.
func TestCanonical(t *testing.T) {
	choice := &settings.Setting{Kind: settings.Setting_KIND_CHOICE, Choices: []*settings.SettingChoice{{Value: "corner"}}}
	toggle := &settings.Setting{Kind: settings.Setting_KIND_SWITCH}
	number := &settings.Setting{Kind: settings.Setting_KIND_NUMBER, Min: 0.5, Max: 2, Step: 0.1}
	smooth := &settings.Setting{Kind: settings.Setting_KIND_NUMBER, Min: -1, Max: 1}
	for _, test := range []struct {
		setting *settings.Setting
		value   string
		want    string
		ok      bool
	}{
		{choice, "corner", "corner", true},
		{choice, "Corner", "", false},
		{toggle, "true", "true", true},
		{toggle, "1", "", false},
		{number, "0.70", "0.7", true},
		{number, "2e0", "2", true},
		{number, "0.75", "", false},
		{number, "0.4", "", false},
		{number, "2.1", "", false},
		{number, "NaN", "", false},
		{number, "one", "", false},
		{smooth, "0.123", "0.123", true},
		{smooth, "Inf", "", false},
		{&settings.Setting{}, "", "", false},
	} {
		got, ok := Canonical(test.setting, test.value)
		if ok != test.ok || ok && got != test.want {
			t.Errorf("%s %q: got %q, %v; want %q, %v", test.setting.GetKind(), test.value, got, ok, test.want, test.ok)
		}
	}
}

// TestDefault checks the value a player starts with: the declared one, or the
// first choice, off or the lowest number.
func TestDefault(t *testing.T) {
	choices := []*settings.SettingChoice{{Value: "corner"}, {Value: "center"}}
	for _, test := range []struct {
		setting *settings.Setting
		want    string
	}{
		{&settings.Setting{Kind: settings.Setting_KIND_CHOICE, Choices: choices, DefaultValue: "center"}, "center"},
		{&settings.Setting{Kind: settings.Setting_KIND_CHOICE, Choices: choices}, "corner"},
		{&settings.Setting{Kind: settings.Setting_KIND_CHOICE}, ""},
		{&settings.Setting{Kind: settings.Setting_KIND_SWITCH, DefaultValue: "true"}, "true"},
		{&settings.Setting{Kind: settings.Setting_KIND_SWITCH}, "false"},
		{&settings.Setting{Kind: settings.Setting_KIND_NUMBER, Min: 1.5, Max: 3, DefaultValue: "2.0"}, "2"},
		{&settings.Setting{Kind: settings.Setting_KIND_NUMBER, Min: 1.5, Max: 3}, "1.5"},
		{&settings.Setting{}, ""},
	} {
		if got := Default(test.setting); got != test.want {
			t.Errorf("%v starts at %q, want %q", test.setting, got, test.want)
		}
	}
}

// TestFind finds a declared setting by its key alone.
func TestFind(t *testing.T) {
	manifest := &wasm.Manifest{Settings: []*settings.Setting{{Key: "layout"}, {Key: "size"}}}
	if got := Find(manifest, "size"); got != manifest.GetSettings()[1] {
		t.Errorf("found %v, want size", got)
	}
	if got := Find(manifest, "Size"); got != nil {
		t.Errorf("found %v for a key the mod does not declare", got)
	}
}
