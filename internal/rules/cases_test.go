package rules

import (
	"encoding/json"
	"os"
	"testing"
)

// cases are the inputs and answers of the rules each language writes for
// itself. The host's answer is the right one.
type cases struct {
	// Numbers are texts of a number.
	Numbers []struct {
		// Text is the text to read.
		Text string `json:"text"`
		// Written is the number as text again, or empty when Text is refused.
		Written string `json:"written"`
	} `json:"numbers"`
	// Slugs are texts of a slug.
	Slugs []struct {
		// Text is the text to check.
		Text string `json:"text"`
		// Taken is whether Text is a slug.
		Taken bool `json:"taken"`
	} `json:"slugs"`
}

// TestCases answers each shared case.
func TestCases(t *testing.T) {
	// Read the cases.
	data, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	shared := &cases{}
	if err := json.Unmarshal(data, shared); err != nil {
		t.Fatal(err)
	}

	// Answer each.
	for _, c := range shared.Numbers {
		var written string
		if number, ok := Number(c.Text); ok {
			written = NumberText(number)
		}
		if written != c.Written {
			t.Errorf("number %q is written %q, want %q", c.Text, written, c.Written)
		}
	}
	for _, c := range shared.Slugs {
		if taken := Slug(c.Text) == nil; taken != c.Taken {
			t.Errorf("slug %q is taken: %v, want %v", c.Text, taken, c.Taken)
		}
	}
}
