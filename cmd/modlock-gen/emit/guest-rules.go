package emit

import (
	"fmt"
	"strings"

	"github.com/paralin/modlock/cmd/modlock-gen/schema"
	"github.com/paralin/modlock/src/wasm/sdk"
	"github.com/pkg/errors"
)

// guest says how a mod library spells the checks of a word and a path.
type guest struct {
	// Word formats the check of a word from the characters it takes beside letters,
	// digits and '_'.
	Word string
	// Path formats the check of a path from those characters and its suffix.
	Path string
	// Escape prefixes each of the characters where the library places them in a
	// pattern, or is empty.
	Escape string
}

// The libraries whose checks call a function that matches words. Go matches them
// itself, since a pattern would add the regular expressions to every mod.
var (
	goGuest     = guest{Word: "isWord(text, %q)", Path: "isPath(text, %q, %q)"}
	luauGuest   = guest{Word: "isWord(text, %q)", Path: "isPath(text, %q, %q)", Escape: "%"}
	pythonGuest = guest{Word: "_is_word(text, %q)", Path: "_is_path(text, %q, %q)", Escape: "\\"}
)

// writeGuestRules returns the writer of the rules file of a mod library, from the
// template name.
func writeGuestRules(name string, g guest) func(*schema.Schema) ([]byte, error) {
	return func(s *schema.Schema) ([]byte, error) {
		funcs := ruleFuncs(s, sdk.Side_GUEST, columns)
		funcs["check"] = g.check
		return render(name, funcs, s)
	}
}

// check returns the expression that reports whether text follows rule.
func (g guest) check(rule *schema.EnumValue) (string, error) {
	// Escape the characters a pattern would read.
	extra := rule.Shape.GetExtra()
	if g.Escape != "" {
		var b strings.Builder
		for _, r := range extra {
			b.WriteString(g.Escape + string(r))
		}
		extra = b.String()
	}

	// A library checks no other form and no bound yet.
	switch {
	case rule.Shape.GetMax() != 0 || rule.Shape.GetPrefix() != "":
		return "", errors.Errorf("the mod libraries check no bound or prefix of %s", rule.Name)
	case rule.Shape.GetForm() == sdk.Shape_WORD && rule.Shape.GetSuffix() == "":
		return fmt.Sprintf(g.Word, extra), nil
	case rule.Shape.GetForm() == sdk.Shape_PATH:
		return fmt.Sprintf(g.Path, extra, rule.Shape.GetSuffix()), nil
	}
	return "", errors.Errorf("the mod libraries check no %s", rule.Shape.GetForm())
}
