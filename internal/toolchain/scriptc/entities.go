package scriptc

import (
	"bytes"
	"regexp"
	"slices"
	"strings"

	"github.com/pkg/errors"
)

// The entity module and the names in it that TrimEntities treats apart.
const (
	// entitiesModule is the library module that declares every entity class.
	entitiesModule = "modlock/entities"
	// createName is the function that creates an entity by its designer name.
	createName = "create"
	// designersName is the table create finds a designer name in, which holds
	// one name on each line.
	designersName = "designers"
)

// EntityUses is what a program uses of the library's entity module. scriptc
// compiles every declaration of a module that the program imports, and this
// one declares over a thousand classes, so a build gives scriptc only what the
// program uses. The zero value uses nothing.
type EntityUses struct {
	// names are the declarations the program imports.
	names map[string]bool
	// designers are the designer names it creates.
	designers map[string]bool
	// everyDesigner reports a use of create that does not name its designer.
	everyDesigner bool
	// whole reports an import of the module that does not name what it takes.
	whole bool
}

// Any reports whether the program uses the module at all.
func (u *EntityUses) Any() bool { return u.whole || len(u.names) > 0 }

// Untraced reports whether a use so far does not say which classes it takes,
// so that the build must keep every class it could mean.
func (u *EntityUses) Untraced() bool { return u.whole || u.everyDesigner }

// Add notes what one of the program's source files uses. tsx tells whether the
// file holds JSX.
func (u *EntityUses) Add(source []byte, tsx bool) error {
	// Most files do not name the module.
	if !bytes.Contains(source, []byte(entitiesModule)) {
		return nil
	}
	tokens, err := tokensOf(source, tsx)
	if err != nil {
		return err
	}

	// Read the import before each mention of the module, and where it ends. A
	// mention that imports nothing, such as a test's mock, uses nothing.
	creates := map[string]bool{}
	imported := make([]bool, len(tokens))
	for i, token := range tokens {
		if i == 0 || !isQuoted(token) || token[1:len(token)-1] != entitiesModule {
			continue
		}
		called := i > 1 && tokens[i-1] == "(" && (tokens[i-2] == "import" || tokens[i-2] == "require")
		if tokens[i-1] != "from" && !called {
			continue
		}
		start, names, ok := namedImport(tokens[:i])
		if !ok {
			u.whole = true
			return nil
		}
		for j := start; j < i; j++ {
			imported[j] = true
		}
		for local, name := range names {
			u.name(name)
			if name == createName {
				creates[local] = true
			}
		}
	}

	// Read the designer name each call of create gives. A property that has the
	// same name is something else.
	for i, token := range tokens {
		property := i > 0 && tokens[i-1] == "." && (i < 2 || tokens[i-2] != ".")
		if imported[i] || property || !creates[token] {
			continue
		}
		if !namesDesigner(tokens[i+1:]) {
			u.everyDesigner = true
			continue
		}
		if u.designers == nil {
			u.designers = map[string]bool{}
		}
		u.designers[tokens[i+2][1:len(tokens[i+2])-1]] = true
	}
	return nil
}

// namesDesigner reports whether tokens, which follow create, call it with a
// string literal as the whole first argument. A literal that an operator or a
// cast follows is only part of the name.
func namesDesigner(tokens []string) bool {
	return len(tokens) > 2 && tokens[0] == "(" && isQuoted(tokens[1]) && (tokens[2] == "," || tokens[2] == ")")
}

// name notes the use of a declaration.
func (u *EntityUses) name(name string) {
	if u.names == nil {
		u.names = map[string]bool{}
	}
	u.names[name] = true
}

// namedImport reads the end of tokens as an import of names up to its from. It
// returns where the import starts and each name by what the file calls it, or
// false for any other form, such as a namespace import or a re-export.
func namedImport(tokens []string) (int, map[string]string, bool) {
	// Find the braces between import and from.
	end := len(tokens) - 2
	if end < 0 || tokens[end+1] != "from" || tokens[end] != "}" {
		return 0, nil, false
	}
	open := end
	for open >= 0 && tokens[open] != "{" {
		open--
	}
	start := open - 1
	if start > 0 && tokens[start] == "type" {
		start--
	}
	if start < 0 || tokens[start] != "import" {
		return 0, nil, false
	}

	// Read each name in them: name, type name, or either with as local.
	names := map[string]string{}
	for list := tokens[open+1 : end]; len(list) > 0; {
		comma := slices.Index(list, ",")
		if comma < 0 {
			comma = len(list)
		}
		item := list[:comma]
		list = list[min(comma+1, len(list)):]
		if len(item) > 1 && item[0] == "type" && item[1] != "as" {
			item = item[1:]
		}
		switch {
		case len(item) == 0:
		case len(item) == 1:
			names[item[0]] = item[0]
		case len(item) == 3 && item[1] == "as":
			names[item[2]] = item[0]
		default:
			return 0, nil, false
		}
	}
	return start, names, true
}

// isQuoted reports whether token is a string literal.
func isQuoted(token string) bool { return token[0] == '\'' || token[0] == '"' }

// tokensOf returns the tokens of a source file, without its comments.
func tokensOf(source []byte, tsx bool) ([]string, error) {
	var tokens []string
	l := &lowerer{src: source, jsx: tsx, note: func(token string) { tokens = append(tokens, token) }}
	if _, err := l.code(&strings.Builder{}, false); err != nil {
		return nil, errors.Wrapf(err, "line %d", l.line())
	}
	return tokens, nil
}

// declarationPattern matches the first line of a declaration in the generated
// entity module, where each one starts a line and what it holds is indented.
var declarationPattern = regexp.MustCompile(`(?m)^(?:export )?(?:class|const|function|interface|type) (\w+)`)

// designerPattern matches one designer name's line in the designers table.
var designerPattern = regexp.MustCompile(`(?m)^  (\w+): \{.*\n`)

// TrimEntities returns source, the library's entity module, with only the
// declarations uses needs, directly or through one another. It blanks the
// others, which keeps each line at its number. It returns source as it is when
// uses does not say what it takes, or takes a name the module lacks.
func TrimEntities(source []byte, uses *EntityUses) ([]byte, error) {
	// Split the module into its declarations.
	if uses.whole {
		return source, nil
	}
	starts := declarationPattern.FindAllSubmatchIndex(source, -1)
	declarations := make(map[string][]byte, len(starts))
	order := make([]string, len(starts))
	for i, at := range starts {
		end := len(source)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		order[i] = string(source[at[2]:at[3]])
		declarations[order[i]] = source[at[0]:end]
	}

	// Keep the whole table for a use of it that names no designer.
	needed := map[string]bool{}
	for name := range uses.names {
		if declarations[name] == nil {
			return source, nil
		}
		if name == createName {
			continue
		}
		if err := need(declarations, name, needed); err != nil {
			return nil, err
		}
	}
	if uses.names[createName] && !uses.everyDesigner && !needed[designersName] {
		table, ok := trimDesigners(declarations[designersName], uses.designers)
		if !ok {
			return source, nil
		}
		declarations[designersName] = table
	}
	if uses.names[createName] {
		if err := need(declarations, createName, needed); err != nil {
			return nil, err
		}
	}

	// Write what is needed, after the module's own imports.
	if len(starts) == 0 {
		return source, nil
	}
	trimmed := slices.Clone(source[:starts[0][0]])
	for _, name := range order {
		if needed[name] {
			trimmed = append(trimmed, declarations[name]...)
		} else {
			trimmed = append(trimmed, blank(declarations[name])...)
		}
	}
	return trimmed, nil
}

// need adds name and every declaration it refers to, directly or through
// another, to needed.
func need(declarations map[string][]byte, name string, needed map[string]bool) error {
	for pending := []string{name}; len(pending) > 0; {
		// Take one that is not in yet.
		name := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if needed[name] {
			continue
		}
		needed[name] = true

		// A word in its code that names a declaration refers to it.
		tokens, err := tokensOf(declarations[name], false)
		if err != nil {
			return errors.Wrapf(err, "read %s", name)
		}
		for _, token := range tokens {
			if declarations[token] != nil && !needed[token] {
				pending = append(pending, token)
			}
		}
	}
	return nil
}

// trimDesigners blanks every line of the designers table but those of names. It
// returns false when the table lacks one of them.
func trimDesigners(table []byte, names map[string]bool) ([]byte, bool) {
	found := 0
	trimmed := designerPattern.ReplaceAllFunc(table, func(line []byte) []byte {
		if !names[string(designerPattern.FindSubmatch(line)[1])] {
			return blank(line)
		}
		found++
		return line
	})
	return trimmed, found == len(names) && found > 0
}

// blank returns the line breaks of source.
func blank(source []byte) []byte {
	return bytes.Repeat([]byte("\n"), bytes.Count(source, []byte("\n")))
}
