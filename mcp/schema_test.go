package mcp

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// kinds holds an argument of each kind a tool may take that echoArgs lacks.
type kinds struct {
	Slot  uint32   `json:"slot" max:"31"`
	Ratio float64  `json:"ratio,omitempty" min:"-1"`
	Names []string `json:"names,omitempty"`
	Big   int64    `json:"big,omitempty"`
}

// TestDescribe describes each kind with its bounds, and requires only the
// fields without omitempty.
func TestDescribe(t *testing.T) {
	data, err := json.Marshal(describe(reflect.TypeFor[*kinds]()))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"type":"object","properties":{` +
		`"big":{"type":"integer"},` +
		`"names":{"type":"array","items":{"type":"string"}},` +
		`"ratio":{"type":"number","minimum":-1},` +
		`"slot":{"type":"integer","minimum":0,"maximum":31}},` +
		`"required":["slot"],"additionalProperties":false}`
	if string(data) != want {
		t.Errorf("described\n%s\nwant\n%s", data, want)
	}
}

// TestDescribePanics panics on a tool's own mistakes: an argument no client
// can send, and a bound that is no number.
func TestDescribePanics(t *testing.T) {
	for want, described := range map[string]reflect.Type{
		"cannot take a chan int": reflect.TypeFor[struct {
			C chan int `json:"c"`
		}](),
		"Low has a bad min tag": reflect.TypeFor[struct {
			Low int `json:"low" min:"few"`
		}](),
	} {
		func() {
			defer func() {
				if text, _ := recover().(string); !strings.Contains(text, want) {
					t.Errorf("panicked with %q, want %q", text, want)
				}
			}()
			describe(described)
		}()
	}
}

// TestCheck names the argument at fault and what it should have been.
func TestCheck(t *testing.T) {
	arguments := describe(reflect.TypeFor[kinds]())
	for raw, want := range map[string]string{
		`{"slot": 31, "ratio": -1, "names": ["a"], "big": null}`: "",
		`{"slot": 32}`:                            "slot must be at most 31",
		`{"slot": -1}`:                            "slot must be at least 0",
		`{"slot": 1e999}`:                         "slot is out of range",
		`{"slot": "1"}`:                           "slot must be an integer",
		`{"slot": null}`:                          "slot is missing",
		`{"slot": 1, "ratio": true}`:              "ratio must be a number",
		`{"slot": 1, "names": ["a", 2]}`:          "names[1] must be a string",
		`{"slot": 1, "names": {"a": "b"}}`:        "names must be an array",
		`{"slot": 1, "big": 9223372036854775808}`: "big must be an integer",
		`[1]`: "the arguments must be an object",
		`{`:   "read the arguments",
	} {
		if err := arguments.check([]byte(raw)); want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: got %v, want %q", raw, err, want)
		}
	}
}

// TestCheckMap names the entry of a map whose value does not fit.
func TestCheckMap(t *testing.T) {
	named := describe(reflect.TypeFor[echoArgs]())
	if err := named.check([]byte(`{"text": "a", "named": {"x": "y", "z": 1}}`)); err == nil || err.Error() != "named.z must be a string" {
		t.Errorf("got %v, want named.z", err)
	}
}
