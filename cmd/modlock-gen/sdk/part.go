package sdk

import (
	"strings"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/pkg/errors"
)

// partsFile assigns each Host call to the part of the host that answers it.
const partsFile = "src/wasm/host_calls.txt"

// Part is one part of the host: the Host calls one object answers.
type Part struct {
	// Name is the part's name in the file, such as heroes.
	Name string
	// Methods are its calls in the order the Host service declares them, so the
	// generated interface reads as the schema does.
	Methods []*Method
}

// Interface returns the C++ interface of p, such as HeroesCalls.
func (p *Part) Interface() string {
	return lang.Camel(p.Name) + "Calls"
}

// parseParts parses a parts file: lines of a part name, a colon and its calls,
// where an indented line continues the part above it and a line that starts with
// # is a comment. Each of methods belongs to exactly one part.
func parseParts(text string, methods []*Method) ([]*Part, error) {
	// Index the calls and the parts as the file names them.
	calls := make(map[string]bool, len(methods))
	for _, m := range methods {
		calls[m.Name] = true
	}
	owner, named := map[string]*Part{}, map[string]bool{}
	var parts []*Part
	n := 0
	for line := range strings.Lines(text) {
		// Skip blank lines and comments.
		n++
		names := strings.TrimSpace(line)
		if names == "" || names[0] == '#' {
			continue
		}

		// Open a part, unless the line continues the one above it.
		if line[0] != ' ' && line[0] != '\t' {
			name, rest, ok := strings.Cut(names, ":")
			if !ok || !isPartName(name) {
				return nil, errors.Errorf("%s:%d: want a part name, a colon and its calls", partsFile, n)
			}
			if named[name] {
				return nil, errors.Errorf("%s:%d: part %s is listed twice", partsFile, n, name)
			}
			named[name] = true
			parts, names = append(parts, &Part{Name: name}), rest
		}
		if len(parts) == 0 {
			return nil, errors.Errorf("%s:%d: a continuation line needs a part above it", partsFile, n)
		}

		// Give the part its calls.
		for name := range strings.FieldsSeq(names) {
			if !calls[name] {
				return nil, errors.Errorf("%s:%d: Host has no call %s", partsFile, n, name)
			}
			if p := owner[name]; p != nil {
				return nil, errors.Errorf("%s:%d: %s is already in part %s", partsFile, n, name, p.Name)
			}
			owner[name] = parts[len(parts)-1]
		}
	}

	// Fill the parts in the service's order.
	for _, m := range methods {
		p := owner[m.Name]
		if p == nil {
			return nil, errors.Errorf("%s: Host call %s is in no part", partsFile, m.Name)
		}
		p.Methods = append(p.Methods, m)
	}
	return parts, nil
}

// isPartName reports whether name is a lower-case identifier, which names a
// field of HostCalls and, capitalized, its interface.
func isPartName(name string) bool {
	if name == "" || name[0] < 'a' || name[0] > 'z' {
		return false
	}
	return strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789") == ""
}
