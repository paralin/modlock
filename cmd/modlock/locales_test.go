package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paralin/modlock/check"
)

func TestLocalesCLIWorkflow(t *testing.T) {
	dir := t.TempDir()
	localesDir := filepath.Join(dir, check.LocalesDir)
	if err := os.MkdirAll(localesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localesDir, "en.json"), []byte(`{
  "greeting": "Hello {name}",
  "title": "Welcome"
}
`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Init Spanish catalog from en.json.
	if err := runLocalesInit(dir, "spanish", false, os.Stdout); err != nil {
		t.Fatalf("runLocalesInit failed: %v", err)
	}
	esPath := filepath.Join(localesDir, "es.json")
	if _, err := os.Stat(esPath); err != nil {
		t.Fatalf("expected es.json to be created: %v", err)
	}

	// Partial Japanese catalog passes non-strict check and fails --strict.
	jaPath := filepath.Join(localesDir, "ja.json")
	if err := os.WriteFile(jaPath, []byte(`{"title": "ようこそ"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runLocalesCheck(dir, false, os.Stdout); err != nil {
		t.Fatalf("non-strict check failed on partial ja.json: %v", err)
	}
	if err := runLocalesCheck(dir, true, os.Stdout); err == nil {
		t.Fatalf("strict check should fail on missing key in ja.json")
	}

	// Sync fills missing key into ja.json while preserving existing translation.
	if err := runLocalesSync(dir, "ja", os.Stdout); err != nil {
		t.Fatalf("runLocalesSync failed: %v", err)
	}
	if err := runLocalesCheck(dir, true, os.Stdout); err != nil {
		t.Fatalf("strict check failed after sync: %v", err)
	}
	data, err := os.ReadFile(jaPath)
	if err != nil {
		t.Fatal(err)
	}
	got, err := check.ParseLocaleCatalog(data)
	if err != nil {
		t.Fatal(err)
	}
	if got["title"] != "ようこそ" || got["greeting"] != "Hello {name}" {
		t.Fatalf("unexpected synced ja.json: %+v", got)
	}
}
