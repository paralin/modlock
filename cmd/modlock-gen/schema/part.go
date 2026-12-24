package schema

import (
	"strings"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/src/wasm/sdk"
)

// Part is one part of the host: the Host calls one object answers.
type Part struct {
	// Name is the part's name, such as heroes.
	Name string
	// Methods are its calls in the order the Host service declares them, so the
	// generated interface reads as the schema does.
	Methods []*Method
}

// Interface returns the C++ interface of p, such as HeroesCalls.
func (p *Part) Interface() string {
	return lang.Camel(p.Name) + "Calls"
}

// partsOf sorts methods by the part that answers them, in the order the options
// declare the parts.
func partsOf(methods []*Method) []*Part {
	var parts []*Part
	for number := int32(1); ; number++ {
		// Stop past the last part.
		name, ok := sdk.Call_Part_name[number]
		if !ok {
			return parts
		}

		// Collect its calls.
		part := &Part{Name: strings.ToLower(strings.TrimPrefix(name, "PART_"))}
		part.Methods = filter(methods, func(m *Method) bool { return int32(m.Call.GetPart()) == number })
		parts = append(parts, part)
	}
}
