package check

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/pkg/errors"
)

// LocalesDir is the project and built mod directory holding optional per-locale
// JSON translation catalogs, such as locales/en.json, locales/es.json, and
// locales/ja.json.
const LocalesDir = "locales"

const (
	// MaxLocaleFileBytes caps one locale JSON file.
	MaxLocaleFileBytes = 256 * 1024
	// MaxLocalesTotalBytes caps all locale JSON files in one mod combined.
	MaxLocalesTotalBytes = 4 * 1024 * 1024
	// MaxLocaleTagLen caps a BCP-47 locale tag's byte length.
	MaxLocaleTagLen = 16
)

var (
	localeTagPattern   = regexp.MustCompile(`^[a-z]{2,3}(-[A-Z][a-z]{3})?(-([A-Z]{2}|[0-9]{3}))?$`)
	localeKeyPattern   = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,127}$`)
	placeholderPattern = regexp.MustCompile(`\{(?:s:)?([a-zA-Z0-9_.-]+)\}`)
)

// steamLanguageTags maps Steam and Source 2 language names (as $.Language() and
// cl_language return them) to canonical BCP-47 tags.
var steamLanguageTags = map[string]string{
	"arabic":     "ar",
	"brazilian":  "pt-BR",
	"bulgarian":  "bg",
	"czech":      "cs",
	"danish":     "da",
	"dutch":      "nl",
	"english":    "en",
	"finnish":    "fi",
	"french":     "fr",
	"german":     "de",
	"greek":      "el",
	"hungarian":  "hu",
	"indonesian": "id",
	"italian":    "it",
	"japanese":   "ja",
	"koreana":    "ko",
	"korean":     "ko",
	"latam":      "es-419",
	"norwegian":  "no",
	"polish":     "pl",
	"portuguese": "pt",
	"romanian":   "ro",
	"russian":    "ru",
	"schinese":   "zh-Hans",
	"spanish":    "es",
	"swedish":    "sv",
	"tchinese":   "zh-Hant",
	"thai":       "th",
	"turkish":    "tr",
	"ukrainian":  "uk",
	"vietnamese": "vi",
}

// NormalizeLocale converts a Steam language name or loose BCP-47 tag (such as
// "spanish", "latam", "pt_br", or "zh-hans") into a canonical BCP-47 tag, or
// returns "" when raw is not a valid language tag.
func NormalizeLocale(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 32 {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if mapped, ok := steamLanguageTags[lower]; ok {
		return mapped
	}

	// Canonicalize subtag casing: lang (lower), Script (Title), REGION (UPPER).
	parts := strings.Split(strings.ReplaceAll(trimmed, "_", "-"), "-")
	if len(parts) == 0 || len(parts) > 3 {
		return ""
	}
	parts[0] = strings.ToLower(parts[0])
	for i := 1; i < len(parts); i++ {
		sub := parts[i]
		switch len(sub) {
		case 4:
			parts[i] = strings.ToUpper(sub[:1]) + strings.ToLower(sub[1:])
		case 2:
			parts[i] = strings.ToUpper(sub)
		case 3:
			parts[i] = sub
		default:
			return ""
		}
	}
	tag := strings.Join(parts, "-")
	if len(tag) > MaxLocaleTagLen || !localeTagPattern.MatchString(tag) {
		return ""
	}
	return tag
}

// LocaleTag reports whether tag is a canonical BCP-47 locale tag.
func LocaleTag(tag string) error {
	if len(tag) > MaxLocaleTagLen || !localeTagPattern.MatchString(tag) {
		return errors.Errorf("locale tag %q must be a canonical BCP-47 tag such as en, es, ja, es-419, or zh-Hans", tag)
	}
	return nil
}

// LocaleKey reports whether key is a valid translation key.
func LocaleKey(key string) error {
	if !localeKeyPattern.MatchString(key) {
		return errors.Errorf("locale key %q must be 1 to 127 letters, digits, '_', '-' or '.'", key)
	}
	return nil
}

// Placeholders returns the sorted unique placeholder names referenced in text,
// recognizing both {name} and {s:name}.
func Placeholders(text string) []string {
	matches := placeholderPattern.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(matches))
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		name := match[1]
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// ParseLocaleCatalog decodes one UTF-8 JSON object mapping translation keys to
// string templates.
func ParseLocaleCatalog(data []byte) (map[string]string, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("must be valid UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, errors.Wrap(err, "parse JSON")
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, errors.New("must be a JSON object mapping keys to strings")
	}

	entries := make(map[string]string)
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, errors.Wrap(err, "parse JSON key")
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, errors.New("JSON object key must be a string")
		}
		if err := LocaleKey(key); err != nil {
			return nil, err
		}
		if _, dup := entries[key]; dup {
			return nil, errors.Errorf("duplicate key %q", key)
		}
		valTok, err := dec.Token()
		if err != nil {
			return nil, errors.Wrapf(err, "parse value for %q", key)
		}
		val, ok := valTok.(string)
		if !ok {
			return nil, errors.Errorf("value for %q must be a string", key)
		}
		entries[key] = val
	}
	if _, err := dec.Token(); err != nil {
		return nil, errors.Wrap(err, "parse closing '}'")
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, errors.New("unexpected trailing JSON data")
	}
	return entries, nil
}

// LoadLocales reads and validates all locales/*.json catalogs under dist.
// When dist has no locales directory, it returns nil, nil.
func LoadLocales(dist fs.FS) (map[string]map[string]string, error) {
	entries, err := fs.ReadDir(dist, LocalesDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.Wrap(err, "read locales")
	}

	catalogs := make(map[string]map[string]string, len(entries))
	var total int64
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if entry.IsDir() {
			return nil, errors.Errorf("%s/%s: subdirectories are not allowed", LocalesDir, name)
		}
		if path.Ext(name) != ".json" {
			return nil, errors.Errorf("%s/%s: locale catalogs must end in .json", LocalesDir, name)
		}
		tag := strings.TrimSuffix(name, ".json")
		if err := LocaleTag(tag); err != nil {
			return nil, errors.Wrapf(err, "%s/%s", LocalesDir, name)
		}

		data, err := fs.ReadFile(dist, path.Join(LocalesDir, name))
		if err != nil {
			return nil, errors.Wrapf(err, "read %s/%s", LocalesDir, name)
		}
		if len(data) > MaxLocaleFileBytes {
			return nil, errors.Errorf("%s/%s exceeds the %d byte limit", LocalesDir, name, MaxLocaleFileBytes)
		}
		total += int64(len(data))
		if total > MaxLocalesTotalBytes {
			return nil, errors.Errorf("%s exceeds the %d byte total limit", LocalesDir, MaxLocalesTotalBytes)
		}

		catalog, err := ParseLocaleCatalog(data)
		if err != nil {
			return nil, errors.Wrapf(err, "%s/%s", LocalesDir, name)
		}
		catalogs[tag] = catalog
	}
	return catalogs, nil
}

// LocaleFindingKind classifies one difference between a locale catalog and en.
type LocaleFindingKind string

const (
	// LocaleFindingMissing reports a key present in en.json but absent in a target locale.
	LocaleFindingMissing LocaleFindingKind = "missing"
	// LocaleFindingExtra reports a key present in a target locale but absent in en.json.
	LocaleFindingExtra LocaleFindingKind = "extra"
	// LocaleFindingPlaceholderMismatch reports differing {var} placeholders between en.json and a target locale.
	LocaleFindingPlaceholderMismatch LocaleFindingKind = "placeholder_mismatch"
)

// LocaleFinding is one diagnostic comparing a target locale against en.json.
type LocaleFinding struct {
	Locale string            `json:"locale"`
	Key    string            `json:"key"`
	Kind   LocaleFindingKind `json:"kind"`
	Detail string            `json:"detail,omitempty"`
}

// CompareLocales compares every non-"en" catalog against "en" in deterministic
// locale and key order. When "en" is absent, it returns no findings.
func CompareLocales(catalogs map[string]map[string]string) []LocaleFinding {
	base, ok := catalogs["en"]
	if !ok {
		return nil
	}

	tags := make([]string, 0, len(catalogs))
	for tag := range catalogs {
		if tag != "en" {
			tags = append(tags, tag)
		}
	}
	sort.Strings(tags)

	baseKeys := make([]string, 0, len(base))
	for k := range base {
		baseKeys = append(baseKeys, k)
	}
	sort.Strings(baseKeys)

	var findings []LocaleFinding
	for _, tag := range tags {
		target := catalogs[tag]
		for _, key := range baseKeys {
			val, present := target[key]
			if !present {
				findings = append(findings, LocaleFinding{
					Locale: tag,
					Key:    key,
					Kind:   LocaleFindingMissing,
				})
				continue
			}
			wantVars := Placeholders(base[key])
			gotVars := Placeholders(val)
			if !slices.Equal(wantVars, gotVars) {
				findings = append(findings, LocaleFinding{
					Locale: tag,
					Key:    key,
					Kind:   LocaleFindingPlaceholderMismatch,
					Detail: "en has {" + strings.Join(wantVars, ", ") + "}, " + tag + " has {" + strings.Join(gotVars, ", ") + "}",
				})
			}
		}

		extraKeys := make([]string, 0)
		for key := range target {
			if _, ok := base[key]; !ok {
				extraKeys = append(extraKeys, key)
			}
		}
		sort.Strings(extraKeys)
		for _, key := range extraKeys {
			findings = append(findings, LocaleFinding{
				Locale: tag,
				Key:    key,
				Kind:   LocaleFindingExtra,
			})
		}
	}
	return findings
}

// Locales checks a mod's optional locales/ directory. When locales/ is absent,
// it returns nil. Missing keys in non-en locales are permitted so partial
// translations stay opt-in; malformed JSON, invalid tags/keys, size overflows,
// and placeholder mismatches fail.
func Locales(dist fs.FS) error {
	catalogs, err := LoadLocales(dist)
	if err != nil {
		return err
	}
	for _, f := range CompareLocales(catalogs) {
		if f.Kind == LocaleFindingPlaceholderMismatch {
			return errors.Errorf("%s/%s.json: key %q placeholder mismatch: %s", LocalesDir, f.Locale, f.Key, f.Detail)
		}
	}
	return nil
}
