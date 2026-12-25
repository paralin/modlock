package check

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func TestNormalizeLocale(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"english", "en"},
		{"Spanish", "es"},
		{"latam", "es-419"},
		{"japanese", "ja"},
		{"schinese", "zh-Hans"},
		{"tchinese", "zh-Hant"},
		{"brazilian", "pt-BR"},
		{"koreana", "ko"},
		{"es_419", "es-419"},
		{"zh-hans", "zh-Hans"},
		{"pt_br", "pt-BR"},
		{"EN", "en"},
		{"", ""},
		{"../en", ""},
		{"not-a-valid-locale-tag", ""},
		{"en-latn-us", "en-Latn-US"},
		{"en-a", ""},
		{"e", ""},
		{"en-12", ""},
		{"english but far too long to be a tag", ""},
	}
	for _, tc := range cases {
		if got := NormalizeLocale(tc.in); got != tc.want {
			t.Errorf("NormalizeLocale(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestLocalesAbsentIsNoop(t *testing.T) {
	fsys := fstest.MapFS{
		"mod.json": &fstest.MapFile{Data: []byte(`{"slug":"demo"}`)},
	}
	if err := Locales(fsys); err != nil {
		t.Fatalf("Locales on absent directory failed: %v", err)
	}
}

func TestLocalesValidAndPartial(t *testing.T) {
	fsys := fstest.MapFS{
		"locales/en.json": &fstest.MapFile{Data: []byte(`{
			"welcome.heading": "Welcome",
			"welcome.step": "Step {step} of {total}"
		}`)},
		"locales/es.json": &fstest.MapFile{Data: []byte(`{
			"welcome.heading": "Bienvenido",
			"welcome.step": "Paso {step} de {total}"
		}`)},
		"locales/ja.json": &fstest.MapFile{Data: []byte(`{
			"welcome.heading": "ようこそ"
		}`)},
	}
	if err := Locales(fsys); err != nil {
		t.Fatalf("Locales failed on valid partial catalogs: %v", err)
	}
	catalogs, err := LoadLocales(fsys)
	if err != nil {
		t.Fatalf("LoadLocales failed: %v", err)
	}
	findings := CompareLocales(catalogs)
	if len(findings) != 1 || findings[0].Locale != "ja" || findings[0].Key != "welcome.step" || findings[0].Kind != LocaleFindingMissing {
		t.Fatalf("CompareLocales = %+v, want one missing key in ja", findings)
	}
}

// TestLocalesRejectsInvalidInputs refuses each catalog a mod may not ship, and
// names the file and the reason.
func TestLocalesRejectsInvalidInputs(t *testing.T) {
	// Break one catalog at a time.
	for want, file := range map[string]struct{ name, data string }{
		"locales/en.json: parse JSON key":               {"en.json", `{not json}`},
		"locales/en.json: parse JSON":                   {"en.json", ``},
		"locales/en.json: must be a JSON object":        {"en.json", `["a"]`},
		"locales/en.json: must be valid UTF-8":          {"en.json", "{\"a\": \"\xff\"}"},
		`locales/en.json: value for "a" must be`:        {"en.json", `{"a": 123}`},
		`locales/en.json: parse value for "a"`:          {"en.json", `{"a": }`},
		"locales/en.json: parse closing":                {"en.json", `{"a": "1"]`},
		"locales/en.json: unexpected trailing":          {"en.json", `{"a": "1"} {}`},
		`locales/en.json: duplicate key "a"`:            {"en.json", `{"a":"1","a":"2"}`},
		`locales/en.json: locale key "bad key!"`:        {"en.json", `{"bad key!":"1"}`},
		`locales/English.json: locale tag "English"`:    {"English.json", `{"a":"1"}`},
		"locales/en.txt: locale catalogs must end in":   {"en.txt", "hello"},
		"locales/more: subdirectories are not allowed":  {"more/en.json", `{}`},
		"locales/en.json exceeds the 262144 byte limit": {"en.json", `{"a":"` + strings.Repeat("a", MaxLocaleFileBytes) + `"}`},
	} {
		dist := fstest.MapFS{"locales/" + file.name: {Data: []byte(file.data)}}
		if err := Locales(dist); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("got %v, want %q", err, want)
		}
	}

	// Catalogs that each fit may not all fit.
	many := fstest.MapFS{}
	large := []byte(`{"a":"` + strings.Repeat("a", MaxLocaleFileBytes-16) + `"}`)
	for i := range MaxLocalesTotalBytes/len(large) + 1 {
		many[fmt.Sprintf("locales/en-%03d.json", i)] = &fstest.MapFile{Data: large}
	}
	if err := Locales(many); err == nil || !strings.Contains(err.Error(), "byte total limit") {
		t.Errorf("%d large catalogs: got %v", len(many), err)
	}
}

// TestLocalesIgnoresHidden skips an editor's hidden file.
func TestLocalesIgnoresHidden(t *testing.T) {
	catalogs, err := LoadLocales(fstest.MapFS{"locales/.en.json.swp": {Data: []byte("swap")}, "locales/en.json": {Data: []byte(`{"a": "1"}`)}})
	if err != nil || len(catalogs) != 1 || catalogs["en"]["a"] != "1" {
		t.Errorf("got %v, %v; want en alone", catalogs, err)
	}
}

// TestCompareLocales finds what each translation lacks, adds or fills
// differently, in the order of its tag and keys, and nothing without English.
func TestCompareLocales(t *testing.T) {
	// A translation may name a placeholder in either form.
	base := map[string]string{"greet": "Hi {name}", "step": "Step {step} of {total}", "title": "Welcome"}
	catalogs := map[string]map[string]string{
		"en": base,
		"ja": {"greet": "{s:name}", "step": "{total}/{step}", "title": "x"},
		"es": {"greet": "Hola {nombre}", "title": "Hola", "extra": "x"},
		"de": {"greet": "Hallo {name}", "step": "Schritt {step}", "title": "x"},
	}
	want := []LocaleFinding{
		{Locale: "de", Key: "step", Kind: LocaleFindingPlaceholderMismatch, Detail: "en has {step, total}, de has {step}"},
		{Locale: "es", Key: "greet", Kind: LocaleFindingPlaceholderMismatch, Detail: "en has {name}, es has {nombre}"},
		{Locale: "es", Key: "step", Kind: LocaleFindingMissing},
		{Locale: "es", Key: "extra", Kind: LocaleFindingExtra},
	}
	if got := CompareLocales(catalogs); !slices.Equal(got, want) {
		t.Errorf("found %+v, want %+v", got, want)
	}

	// Only a placeholder that differs fails the mod.
	mismatched := fstest.MapFS{"locales/en.json": {Data: []byte(`{"a": "{x}"}`)}, "locales/es.json": {Data: []byte(`{"a": "{y}"}`)}}
	if err := Locales(mismatched); err == nil || !strings.Contains(err.Error(), `locales/es.json: key "a" placeholder mismatch`) {
		t.Errorf("got %v, want the mismatch in es", err)
	}
	extra := fstest.MapFS{"locales/en.json": {Data: []byte(`{"a": "1"}`)}, "locales/es.json": {Data: []byte(`{"b": "1"}`)}}
	if err := Locales(extra); err != nil {
		t.Errorf("a partial translation with a key of its own: %v", err)
	}

	// Without English, nothing compares.
	delete(catalogs, "en")
	if got := CompareLocales(catalogs); got != nil {
		t.Errorf("found %+v without English", got)
	}
}
