package published

import (
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/output/outputtest"
	"github.com/paralin/modlock/publish"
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

// TestPublishHyperlineNamesThePage checks that an upload prints the address of
// the mod's page, on the service it was published to, and the service's
// warnings about the release.
func TestPublishHyperlineNamesThePage(t *testing.T) {
	// Serve a store that holds each release for review.
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		data, _ := (&publish.Release{Slug: "zombie-tag", Version: "1.0.0", Warnings: []string{"Rebuild it."}}).MarshalVT()
		_, _ = w.Write(data)
	}))
	defer service.Close()

	// Publish a small build with a given sign-in.
	dir := t.TempDir()
	for name, content := range map[string]string{"mod.json": "{}", "mod.wasm": "module"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	flags := flag.NewFlagSet("publish", flag.ContinueOnError)
	flags.String("origin", service.URL, "")
	mod := &publish.Mod{Dir: dir, Manifest: &wasm.Manifest{Slug: "zombie-tag", Version: "1.0.0", Entry: "mod.wasm"}}
	session := &publish.Session{Origin: service.URL, Token: "given", ExpiresAt: time.Now().Add(time.Hour).UnixMilli()}
	printed, _ := outputtest.Capture(t, func() (string, error) {
		return "", publishHyperline(cli.NewContext(nil, flags, nil), &output.Printer{}, mod, "zombie-tag 1.0.0", session)
	})

	// The page's address is among what it printed.
	if want := service.URL + "/creators/mods/zombie-tag"; !strings.Contains(printed, want) {
		t.Errorf("printed %q, want %s", printed, want)
	}
	if want := "warning: Rebuild it."; !strings.Contains(printed, want) {
		t.Errorf("printed %q, want %s", printed, want)
	}
}
