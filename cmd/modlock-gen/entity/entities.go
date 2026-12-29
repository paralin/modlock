package entity

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/paralin/modlock/src/host_app/dump"
	"github.com/pkg/errors"
)

// value is the case of EntityValue a key value or input takes, or how a
// library presents it: boolean, integer, number, text, vector, color, or
// angles, which travel as a vector of pitch, yaw and roll.
type value string

// parameters maps each Pulse type an input can take from FireInput to its
// value. An input taking another type, such as an entity handle, has no
// typed method.
var parameters = map[string]value{
	"PVAL_BOOL":            "boolean",
	"PVAL_INT":             "integer",
	"PVAL_FLOAT":           "number",
	"PVAL_STRING":          "text",
	"PVAL_ENTITY_NAME":     "text",
	"PVAL_VEC3":            "vector",
	"PVAL_VEC3_WORLDSPACE": "vector",
	"PVAL_COLOR_RGB":       "color",
}

// identifier matches a key or input name every library can spell as a
// property or method, which leaves out patterns such as position%d.
var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// designer is one designer name a mod creates through a typed constructor.
type designer struct {
	// name is the designer name, such as npc_trooper_boss.
	name string
	// class is the schema class that implements it.
	class string
	// keys is its data description.
	keys *keyMap
	// subclass is the game data entry an entity of the name needs to survive
	// its spawn, or empty when it needs none.
	subclass string
}

// input is one input a typed method sends.
type input struct {
	// name is the input's name, such as Alpha.
	name string
	// description is the input's help text, or empty.
	description string
	// value is how the input's value travels, or empty for an input that
	// takes none.
	value value
}

// entities is what a game dump's entities.json adds to the schema's
// classes: the designer names, their key values and the classes' inputs.
type entities struct {
	// designers are sorted by name.
	designers []designer
	// keyMaps are the data descriptions the designers reach, each after its
	// base.
	keyMaps []*keyMap
	// inputs maps each schema class to the inputs it accepts and its bases
	// do not.
	inputs map[string][]input
}

// everyEntity is the class that accepts the inputs every entity accepts.
const everyEntity = "CBaseEntity"

// readEntities reads entities.json and survey.json from a game dump directory
// and keeps the designer names whose class is one of classes and that the
// survey saw survive their spawn. A data map also takes the keys of the
// components its schema class holds, read from s.
func readEntities(dir string, s *schema, classes []*class) (*entities, error) {
	// Decode the dump and learn which names live.
	data, err := os.ReadFile(filepath.Join(dir, "entities.json"))
	if err != nil {
		return nil, err
	}
	var dumped dump.Entities
	if err := dumped.UnmarshalJSON(data); err != nil {
		return nil, errors.Wrap(err, "decode entities.json")
	}
	lived, err := readSurvey(dir)
	if err != nil {
		return nil, err
	}

	// Index the classes the libraries have and the data descriptions.
	known := map[string]bool{}
	for _, c := range classes {
		known[c.name] = true
	}
	maps := &keyMaps{s: s, dumped: map[string]*dump.DataMap{}, resolved: map[string]*keyMap{}}
	for _, m := range dumped.GetDataMaps() {
		maps.dumped[m.GetName()] = m
	}

	// Keep each designer name that lived, whose class the libraries have and
	// that has a data description, which leaves out the root.
	e := &entities{}
	classOf := map[string]string{"": everyEntity}
	for _, c := range dumped.GetClasses() {
		classOf[c.GetDesignerName()] = c.GetClassName()
		subclass, ok := lived[c.GetDesignerName()]
		if !ok || !known[c.GetClassName()] || c.GetDataMap() == "" || !identifier.MatchString(c.GetDesignerName()) {
			continue
		}
		e.designers = append(e.designers, designer{
			name:     c.GetDesignerName(),
			class:    c.GetClassName(),
			keys:     maps.resolve(c.GetDataMap()),
			subclass: subclass,
		})
	}
	e.keyMaps = maps.order

	// File each input under its class, once.
	e.inputs = map[string][]input{}
	filed := map[[2]string]bool{}
	for _, in := range dumped.GetInputs() {
		class := classOf[in.GetEntity()]
		next, ok := readInput(in)
		if !ok || !known[class] || filed[[2]string{class, next.name}] {
			continue
		}
		filed[[2]string{class, next.name}] = true
		e.inputs[class] = append(e.inputs[class], next)
	}
	return e, nil
}

// readInput reads one input. It reports false for one a library cannot send
// and for a query, which returns its result only to Pulse.
func readInput(in *dump.Input) (input, bool) {
	// Leave out a query and a name some library cannot spell.
	read := input{name: in.GetName(), description: in.GetDescription()}
	if !identifier.MatchString(in.GetName()) || len(in.GetReturns()) != 0 {
		return input{}, false
	}

	// Take at most one value, of a type FireInput carries.
	switch params := in.GetParameters(); len(params) {
	case 0:
		return read, true
	case 1:
		v, ok := parameters[params[0].GetType()]
		read.value = v
		return read, ok
	}
	return input{}, false
}

// readSurvey reads survey.json from a game dump directory and maps each
// designer name an entity of survived to the subclass it needs, empty when
// the name lived without one.
func readSurvey(dir string) (map[string]string, error) {
	// Decode the survey.
	data, err := os.ReadFile(filepath.Join(dir, "survey.json"))
	if err != nil {
		return nil, err
	}
	var survey dump.Survey
	if err := survey.UnmarshalJSON(data); err != nil {
		return nil, errors.Wrap(err, "decode survey.json")
	}

	// A name's construction without a subclass sorts first, so a name that
	// lives alone needs no subclass.
	lived := map[string]string{}
	for _, c := range survey.GetConstructions() {
		_, seen := lived[c.GetDesignerName()]
		if !seen && c.GetStatus() == dump.ConstructionStatus_CONSTRUCTION_STATUS_ALIVE {
			lived[c.GetDesignerName()] = c.GetSubclass()
		}
	}
	return lived, nil
}

// sentence returns text, such as an input's description, as a sentence
// ending in one mark, a period unless it has one, or empty for blank text.
func sentence(text string) string {
	text = strings.TrimSpace(text)
	if text == "" || strings.HasSuffix(text, "?") || strings.HasSuffix(text, "!") {
		return text
	}
	return strings.TrimRight(text, ".") + "."
}

// wrap breaks text into lines of at most 80 columns, each starting with
// prefix and ending in a newline.
func wrap(prefix, text string) string {
	// Close each line before the word that would pass the limit.
	var b strings.Builder
	line := prefix
	for _, word := range strings.Fields(text) {
		if line != prefix && len(line)+1+len(word) > 80 {
			b.WriteString(line + "\n")
			line = prefix
		}
		if line != prefix {
			line += " "
		}
		line += word
	}
	b.WriteString(line + "\n")
	return b.String()
}

// camel joins a snake_case name's words, each capitalized, so
// npc_trooper_boss is NpcTrooperBoss.
func camel(name string) string {
	words := strings.Split(name, "_")
	for i, word := range words {
		if word != "" {
			runes := []rune(word)
			runes[0] = unicode.ToUpper(runes[0])
			words[i] = string(runes)
		}
	}
	return strings.Join(words, "")
}
