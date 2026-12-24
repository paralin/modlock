package rules

import (
	"strings"
	"testing"
)

// TestReports checks that the readers read what the writers write, and refuse what
// the host refuses.
func TestReports(t *testing.T) {
	// Write the lines released hosts read.
	press := &PressReport{Mod: "duel", Node: "root.go:1"}
	action := &ActionReport{Mod: "duel", Node: "pad", Action: "buy", Payload: "hi"}
	for got, want := range map[string]string{
		press.String():  "modlockpress duel root.go:1",
		action.String(): "modlockaction duel pad buy aGk",
		(&ActionReport{Mod: "duel", Node: "pad", Action: "buy"}).String(): "modlockaction duel pad buy",
		(&PressReport{Mod: "My Mod", Node: "go"}).String():                "",
	} {
		if got != want {
			t.Errorf("wrote %q, want %q", got, want)
		}
	}

	// Read them back.
	if read, err := ReadPressReport(press.String()); err != nil || *read != *press {
		t.Errorf("read %+v, %v", read, err)
	}
	if read, err := ReadActionReport(action.String()); err != nil || *read != *action {
		t.Errorf("read %+v, %v", read, err)
	}
	if read, err := ReadActionReport("say hi"); read != nil || err != nil {
		t.Errorf("read %+v, %v from another command", read, err)
	}
	for _, line := range []string{
		"modlockaction duel pad", "modlockaction duel pad buy aGk aGk", "modlockaction duel pad buy =",
		"modlockaction Duel pad buy", "modlockaction duel pad a:b",
		"modlockaction duel pad buy " + strings.Repeat("aGho", 61),
	} {
		if _, err := ReadActionReport(line); err == nil {
			t.Errorf("read %q", line)
		}
	}
}

// TestRules checks one name each rule takes and one it refuses.
func TestRules(t *testing.T) {
	for _, c := range []struct {
		name string
		rule func(string) bool
		good string
		bad  string
	}{
		{"IsNodeId", IsNodeId, "a.b:c-1", "a b"},
		{"IsActionName", IsActionName, "buy.item", "buy:item"},
		{"IsSheetPath", IsSheetPath, "styles/hud.css", "../hud.css"},
		{"IsModSlug", IsModSlug, "gun-game", "gun--game"},
		{"IsLanguageTag", IsLanguageTag, "zh-Hant", "ZH"},
	} {
		if !c.rule(c.good) || c.rule(c.bad) || c.rule("") {
			t.Errorf("%s takes %q: %v, %q: %v", c.name, c.good, c.rule(c.good), c.bad, c.rule(c.bad))
		}
	}
	if RefuseEntityClass("Logic_Script") == nil || RefuseEntityClass("npc_trooper") != nil {
		t.Error("an entity class is refused by the wrong name")
	}
}
