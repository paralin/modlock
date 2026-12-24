// Package settings holds the rules for the settings a mod declares in its
// manifest: which declarations a build may carry, which values each setting
// accepts, and the value a player starts with. Hosts without a settings
// service keep players' values in a File.
package settings

import (
	"math"
	"regexp"
	"slices"
	"strconv"

	"github.com/paralin/modlock/internal/rules"
	"github.com/paralin/modlock/src/wasm"
	settingspb "github.com/paralin/modlock/src/wasm/settings"
	"github.com/pkg/errors"
)

const (
	// limit bounds how many settings a mod declares.
	limit = 32
	// choiceLimit bounds the choices of one setting, enough for a choice of
	// every hero.
	choiceLimit = 64
	// labelLimit bounds a setting or choice label, in bytes.
	labelLimit = 64
)

var (
	// keyPattern matches a setting key.
	keyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	// valuePattern matches a choice value.
	valuePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,32}$`)
)

// Find returns the setting named key that manifest declares, or nil.
func Find(manifest *wasm.Manifest, key string) *settingspb.Setting {
	for _, setting := range manifest.GetSettings() {
		if setting.GetKey() == key {
			return setting
		}
	}
	return nil
}

// Canonical returns value as the setting holds it and whether the setting
// accepts it: a choice's value, "true" or "false", or a number from min to
// max on a step from min.
func Canonical(setting *settingspb.Setting, value string) (string, bool) {
	switch setting.GetKind() {
	case settingspb.Setting_KIND_CHOICE:
		ok := slices.ContainsFunc(setting.GetChoices(), func(c *settingspb.SettingChoice) bool { return c.GetValue() == value })
		return value, ok
	case settingspb.Setting_KIND_SWITCH:
		return value, value == "true" || value == "false"
	case settingspb.Setting_KIND_NUMBER:
		number, ok := rules.Number(value)
		if !ok || !holds(setting, number) {
			return "", false
		}
		return rules.NumberText(number), true
	}
	return "", false
}

// holds reports whether number is from setting's min to its max, on a step
// from its min.
func holds(setting *settingspb.Setting, number float64) bool {
	if !(number >= setting.GetMin() && number <= setting.GetMax()) {
		return false
	}
	steps := 0.0
	if step := setting.GetStep(); step > 0 {
		steps = (number - setting.GetMin()) / step
	}
	return math.Abs(steps-math.Round(steps)) <= 1e-9
}

// Default returns the value a player starts with: the declared default, or
// the first choice, off or min when the setting declares none.
func Default(setting *settingspb.Setting) string {
	if value, ok := Canonical(setting, setting.GetDefaultValue()); ok {
		return value
	}
	switch setting.GetKind() {
	case settingspb.Setting_KIND_CHOICE:
		if len(setting.GetChoices()) != 0 {
			return setting.GetChoices()[0].GetValue()
		}
	case settingspb.Setting_KIND_SWITCH:
		return "false"
	case settingspb.Setting_KIND_NUMBER:
		return rules.NumberText(setting.GetMin())
	}
	return ""
}

// Validate checks the settings manifest declares.
func Validate(manifest *wasm.Manifest) error {
	// Check each setting, and that no key is declared twice.
	settings := manifest.GetSettings()
	if len(settings) > limit {
		return errors.Errorf("mod.json declares more than %d settings", limit)
	}
	seen := make(map[string]struct{}, len(settings))
	for _, setting := range settings {
		if err := validate(setting); err != nil {
			return err
		}
		if _, dup := seen[setting.GetKey()]; dup {
			return errors.Errorf("mod.json declares setting %q twice", setting.GetKey())
		}
		seen[setting.GetKey()] = struct{}{}
	}
	return nil
}

// validate checks one declared setting.
func validate(setting *settingspb.Setting) error {
	// Check the name the code knows the setting by and the one players see.
	key := setting.GetKey()
	if !keyPattern.MatchString(key) {
		return errors.Errorf("setting %q key must be up to 64 letters, digits and underscores, not starting with a digit", key)
	}
	if label := setting.GetLabel(); label == "" || len(label) > labelLimit {
		return errors.Errorf("setting %q needs a label of at most %d bytes", key, labelLimit)
	}

	// Check the values its kind allows.
	switch setting.GetKind() {
	case settingspb.Setting_KIND_CHOICE:
		choices := setting.GetChoices()
		if len(choices) == 0 || len(choices) > choiceLimit {
			return errors.Errorf("setting %q lists 1 to %d choices", key, choiceLimit)
		}
		seen := make(map[string]struct{}, len(choices))
		for _, choice := range choices {
			if !valuePattern.MatchString(choice.GetValue()) || len(choice.GetLabel()) > labelLimit {
				return errors.Errorf("setting %q choice %q must be a short word with a short label", key, choice.GetValue())
			}
			if _, dup := seen[choice.GetValue()]; dup {
				return errors.Errorf("setting %q lists choice %q twice", key, choice.GetValue())
			}
			seen[choice.GetValue()] = struct{}{}
		}
	case settingspb.Setting_KIND_SWITCH:
	case settingspb.Setting_KIND_NUMBER:
		if !(setting.GetMin() < setting.GetMax()) || setting.GetStep() < 0 {
			return errors.Errorf("setting %q needs a min below its max and a step of zero or more", key)
		}
	default:
		return errors.Errorf("setting %q kind must be KIND_CHOICE, KIND_SWITCH or KIND_NUMBER", key)
	}

	// Check that a declared default is one of those values.
	if value := setting.GetDefaultValue(); value != "" && !declares(setting, value) {
		return errors.Errorf("setting %q default %q is not one of its values", key, value)
	}
	return nil
}

// declares reports whether a manifest may declare value as setting's default.
// A number may be written as Go reads it, such as +5 or 1_0, which published
// mods rely on. Canonical does not take those, so their players start at the
// setting's min, as on a server.
func declares(setting *settingspb.Setting, value string) bool {
	if setting.GetKind() != settingspb.Setting_KIND_NUMBER {
		_, ok := Canonical(setting, value)
		return ok
	}
	number, err := strconv.ParseFloat(value, 64)
	return err == nil && holds(setting, number)
}
