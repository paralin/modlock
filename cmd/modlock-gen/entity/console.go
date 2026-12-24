package entity

import (
	"strings"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/src/host_app/dump"
)

// readConsole reads console.json from a game dump directory, keeping each
// variable of a scalar or string type and each command whose name every library
// can spell. A variable of another type, such as a vector or a color, has no
// typed setter.
func (g *Game) readConsole(dir string) error {
	// Decode the dump.
	var dumped dump.Console
	if err := readDump(dir, "console.json", &dumped); err != nil {
		return err
	}

	// Keep what a library can set and run.
	for _, v := range dumped.GetVariables() {
		typ := strings.ToLower(strings.TrimPrefix(v.GetType().String(), "CONSOLE_VARIABLE_TYPE_"))
		if (typ == "string" || goNumbers[typ] != "" || typ == "bool") && identifier.MatchString(v.GetName()) {
			g.Variables = append(g.Variables, &Variable{Name: v.GetName(), Doc: lang.Sentence(v.GetHelp()), Type: typ})
		}
	}
	for _, c := range dumped.GetCommands() {
		if identifier.MatchString(c.GetName()) {
			g.Commands = append(g.Commands, &Variable{Name: c.GetName(), Doc: lang.Sentence(c.GetHelp())})
		}
	}
	return nil
}

// variableNames returns the names of the variables whose type is typ in l.
func (g *Game) variableNames(l *lang.Language, typ string) []string {
	var names []string
	for _, v := range g.Variables {
		if l.Scalar(v.Kind()) == typ {
			names = append(names, v.Name)
		}
	}
	return names
}
