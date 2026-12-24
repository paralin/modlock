package entity

import (
	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/src/host_app/dump"
)

// parameters maps each Pulse type an input can take from FireInput to the case
// of EntityValue it travels as. An input taking another type, such as an entity
// handle, has no typed method.
var parameters = map[string]string{
	"PVAL_BOOL": "boolean", "PVAL_INT": "integer", "PVAL_FLOAT": "number", "PVAL_STRING": "text", "PVAL_ENTITY_NAME": "text",
	"PVAL_VEC3": "vector", "PVAL_VEC3_WORLDSPACE": "vector", "PVAL_COLOR_RGB": "color",
}

// Input is one input a typed method sends.
type Input struct {
	// Name is the input's name, such as Alpha.
	Name string
	// Doc is the input's help text as a sentence, or empty.
	Doc string
	// Value is how the input's value travels, or empty for an input that takes
	// none.
	Value string
}

// readInput returns the input d declares, or nil for one a library cannot send
// and for a query that returns its result only to Pulse.
func readInput(d *dump.Input) *Input {
	// Require a name a library can spell and at most one value.
	values := d.GetParameters()
	if !identifier.MatchString(d.GetName()) || len(d.GetReturns()) != 0 || len(values) > 1 {
		return nil
	}

	// Require a value FireInput sends.
	in := &Input{Name: d.GetName(), Doc: lang.Sentence(d.GetDescription())}
	if len(values) == 1 {
		in.Value = parameters[values[0].GetType()]
		if in.Value == "" {
			return nil
		}
	}
	return in
}
