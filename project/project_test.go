package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paralin/modlock/check"
	"github.com/paralin/modlock/src/wasm"
)

// TestManifestRoundTrip checks that Open reads what WriteManifest writes,
// including enums by name, quoted text and nested messages, and that the
// built manifest keeps the fields Modlock does not read.
func TestManifestRoundTrip(t *testing.T) {
	// Write a source manifest.
	dir := t.TempDir()
	written := &wasm.Manifest{
		Slug:     "parry-ball",
		Name:     `Parry "Ball"`,
		Version:  "0.1.0",
		Language: wasm.Manifest_LANGUAGE_GO,
		Movement: &wasm.Movement{Model: wasm.Movement_MODEL_QUAKEWORLD, Scale: 1.25},
	}
	if err := WriteManifest(filepath.Join(dir, ManifestFile), written); err != nil {
		t.Fatal(err)
	}

	// Read it back as a project.
	opened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !opened.Manifest.EqualVT(written) {
		t.Fatalf("read %v, wrote %v", opened.Manifest, written)
	}
	data, err := os.ReadFile(filepath.Join(dir, ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"slug\": \"parry-ball\",\n  \"name\": \"Parry \\\"Ball\\\"\",\n  \"version\": \"0.1.0\",\n  \"language\": \"LANGUAGE_GO\",\n  \"movement\": {\n    \"model\": \"MODEL_QUAKEWORLD\",\n    \"scale\": 1.25\n  }\n}\n"
	if string(data) != want {
		t.Fatalf("wrote %q, want %q", data, want)
	}

	// A store's field in the project's mod.json passes into the built one,
	// which names the runtime, the entry and this Modlock in place of the
	// language and any version the source claims.
	previous := Version
	Version = "v1.2.3"
	defer func() { Version = previous }()
	source := strings.Replace(want, "{\n", "{\n  \"summary\": \"A ring duel.\",\n  \"modlockVersion\": \"v9.9.9\",\n", 1)
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(opened.Output(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := opened.writeBuiltManifest(wasm.Manifest_RUNTIME_WASM, Entry); err != nil {
		t.Fatal(err)
	}
	built, err := os.ReadFile(filepath.Join(opened.Output(), ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{`"summary": "A ring duel."`, `"runtime": "RUNTIME_WASM"`, `"entry": "mod.wasm"`, `"modlockVersion": "v1.2.3"`} {
		if !strings.Contains(string(built), line) {
			t.Fatalf("built %s, want %s in it", built, line)
		}
	}
	if strings.Contains(string(built), "language") {
		t.Fatalf("built %s names the language", built)
	}
}

// TestShipDirLocales checks that locales/ is optional (absent leaves no
// build/locales/) and ships unchanged into build/locales/ when present.
func TestShipDirLocales(t *testing.T) {
	dir := t.TempDir()
	p := &Project{Dir: dir, Manifest: &wasm.Manifest{Slug: "demo", Version: "0.1.0", Language: wasm.Manifest_LANGUAGE_TYPESCRIPT}}
	if err := os.MkdirAll(p.Output(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := p.shipDir(check.LocalesDir); err != nil {
		t.Fatalf("shipDir on absent locales failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(p.Output(), check.LocalesDir)); !os.IsNotExist(err) {
		t.Fatalf("expected no build/locales when source locales/ is absent, got err=%v", err)
	}

	// Add optional en, es, and partial ja catalogs and verify shipping and validation.
	srcLocales := filepath.Join(dir, check.LocalesDir)
	if err := os.MkdirAll(srcLocales, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"en.json": `{"title": "Welcome", "step": "Step {step}"}`,
		"es.json": `{"title": "Bienvenido", "step": "Paso {step}"}`,
		"ja.json": `{"title": "ようこそ"}`,
	} {
		if err := os.WriteFile(filepath.Join(srcLocales, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := check.Locales(os.DirFS(dir)); err != nil {
		t.Fatalf("check.Locales failed: %v", err)
	}
	if err := p.shipDir(check.LocalesDir); err != nil {
		t.Fatalf("shipDir failed: %v", err)
	}
	if err := check.Locales(os.DirFS(p.Output())); err != nil {
		t.Fatalf("check.Locales on built output failed: %v", err)
	}
}
