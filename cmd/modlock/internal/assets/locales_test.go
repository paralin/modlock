package assets

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paralin/modlock/check"
)

// TestLocalesCLIWorkflow starts a catalog from the source, checks one that
// lacks a key, and adds the key while keeping the translations it has.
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
	if err := initLocale(dir, "spanish", false, os.Stdout); err != nil {
		t.Fatalf("initLocale failed: %v", err)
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
	if err := checkLocales(dir, false, os.Stdout); err != nil {
		t.Fatalf("non-strict check failed on partial ja.json: %v", err)
	}
	if err := checkLocales(dir, true, os.Stdout); err == nil {
		t.Fatalf("strict check should fail on missing key in ja.json")
	}

	// Sync fills missing key into ja.json while preserving existing translation.
	if err := syncLocale(dir, "ja", os.Stdout); err != nil {
		t.Fatalf("syncLocale failed: %v", err)
	}
	if err := checkLocales(dir, true, os.Stdout); err != nil {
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

// TestLocalesCheckReports counts each catalog's keys and names what is missing,
// extra or mismatched, failing only on a mismatched placeholder.
func TestLocalesCheckReports(t *testing.T) {
	// A project needs no catalogs, and one without a source only counts them.
	useProject(t, nil)
	if text := printed(t, "locales", "check"); text != "no locales/ directory found (optional)\n" {
		t.Errorf("a project without catalogs printed %q", text)
	}
	if err := writeFile("other/locales/de.json", []byte(`{"title":"Hallo"}`)); err != nil {
		t.Fatal(err)
	}
	if text := printed(t, "locales", "check", "other"); text != "de: 1 keys\n" {
		t.Errorf("a project without a source printed %q", text)
	}

	// Compare catalogs with the source's.
	for name, data := range map[string]string{
		"en": `{"title":"Welcome","greeting":"Hello {name}"}`,
		"de": `{"title":"Hallo","more":"Mehr"}`,
	} {
		if err := writeFile("locales/"+name+".json", []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	const want = "de: 1/2 keys\nen: 2 keys (source)\nmissing: locales/de.json: greeting\nextra: locales/de.json: more\n"
	if text := printed(t, "locales", "check"); text != want {
		t.Errorf("check printed %q, want %q", text, want)
	}
	refused(t, "1 missing translation key(s) found", "locales", "check", "--strict")

	// A translation that lost its placeholder breaks the text.
	if err := writeFile("locales/de.json", []byte(`{"title":"Hallo","greeting":"Hallo"}`)); err != nil {
		t.Fatal(err)
	}
	refused(t, "1 placeholder mismatch(es) found", "locales", "check")
}

// TestLocalesRefusals names what a command lacks and keeps a catalog that
// exists unless told to replace it.
func TestLocalesRefusals(t *testing.T) {
	// Both commands need a tag and a source.
	useProject(t, nil)
	for _, command := range []string{"init", "sync"} {
		refused(t, "usage: modlock locales "+command, "locales", command)
		refused(t, "invalid locale tag", "locales", command, "?")
		refused(t, "read locales/en.json", "locales", command, "de")
	}

	// Init keeps a catalog, and sync needs one.
	if err := writeFile("locales/en.json", []byte(`{"title":"Welcome"}`)); err != nil {
		t.Fatal(err)
	}
	refused(t, "de.json", "locales", "sync", "de")
	printed(t, "locales", "init", "de")
	refused(t, "already exists", "locales", "init", "de")
	printed(t, "locales", "init", "--force", "de")

	// Sync cannot add to a catalog it cannot read.
	if err := writeFile("locales/de.json", []byte("{")); err != nil {
		t.Fatal(err)
	}
	refused(t, "de.json", "locales", "sync", "de")
}
