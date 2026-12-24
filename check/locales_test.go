package check

import (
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

func TestLocalesRejectsInvalidInputs(t *testing.T) {
	badCases := map[string]fstest.MapFS{
		"malformed json": {
			"locales/en.json": &fstest.MapFile{Data: []byte(`{not json}`)},
		},
		"non-string value": {
			"locales/en.json": &fstest.MapFile{Data: []byte(`{"a": 123}`)},
		},
		"duplicate key": {
			"locales/en.json": &fstest.MapFile{Data: []byte(`{"a":"1","a":"2"}`)},
		},
		"bad tag": {
			"locales/English.json": &fstest.MapFile{Data: []byte(`{"a":"1"}`)},
		},
		"bad key": {
			"locales/en.json": &fstest.MapFile{Data: []byte(`{"bad key!":"1"}`)},
		},
		"non-json file": {
			"locales/en.txt": &fstest.MapFile{Data: []byte(`hello`)},
		},
		"placeholder mismatch": {
			"locales/en.json": &fstest.MapFile{Data: []byte(`{"step":"Step {step} of {total}"}`)},
			"locales/es.json": &fstest.MapFile{Data: []byte(`{"step":"Paso {step}"}`)},
		},
	}
	for name, fsys := range badCases {
		if err := Locales(fsys); err == nil {
			t.Errorf("%s: expected error, got nil", name)
		}
	}
}
