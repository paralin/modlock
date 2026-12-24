package main

import (
	"strings"
	"testing"

	"github.com/paralin/modlock/src/wasm"
)

// TestCheckRuntime checks that publish refuses a RUNTIME_WASM mod built for
// QuickJS unless the fallback is allowed, and passes every other build.
func TestCheckRuntime(t *testing.T) {
	wasmRuntime, quickjs := wasm.Manifest_RUNTIME_WASM, wasm.Manifest_RUNTIME_QUICKJS
	cases := []struct {
		name          string
		asked, built  wasm.Manifest_Runtime
		allowFallback bool
		refused       bool
	}{
		{"compiled", wasmRuntime, wasmRuntime, false, false},
		{"fell back", wasmRuntime, quickjs, false, true},
		{"fell back, allowed", wasmRuntime, quickjs, true, false},
		{"asks for QuickJS", quickjs, quickjs, false, false},
		{"asks for nothing", wasm.Manifest_RUNTIME_UNKNOWN, quickjs, false, false},
	}
	for _, c := range cases {
		err := checkRuntime(c.asked, c.built, c.allowFallback)
		if (err != nil) != c.refused {
			t.Errorf("%s: checkRuntime returned %v, want refused %v", c.name, err, c.refused)
		}
	}
}

// TestGivenSession checks that --session-file - reads standard input, and that
// an error never repeats what it read.
func TestGivenSession(t *testing.T) {
	session, err := givenSession("-", strings.NewReader(`{"origin":"https://example.com","token":"secret","expiresAt":"5"}`))
	if err != nil || session.GetToken() != "secret" || session.GetExpiresAt() != 5 {
		t.Fatalf("standard input gave %v: %v", session, err)
	}
	if session, err := givenSession("", nil); session != nil || err != nil {
		t.Errorf("no flag gave %v: %v", session, err)
	}
	for _, input := range []string{"", "{}", `{"token":"secret"`} {
		if _, err := givenSession("-", strings.NewReader(input)); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%q gave %v, want an error without its content", input, err)
		}
	}
}
