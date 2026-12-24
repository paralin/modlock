package sandbox

import (
	"testing"
	"testing/fstest"
)

// TestReadBuildChecksTheSlug refuses a build whose slug would name a directory
// outside the one that keeps the mod's files, in the words check.Mod uses.
func TestReadBuildChecksTheSlug(t *testing.T) {
	for slug, want := range map[string]string{
		"hello":         "",
		"../../escaped": `mod.json: the slug "../../escaped" must be lowercase letters, digits and single hyphens`,
		"..":            `mod.json: the slug ".." must be lowercase letters, digits and single hyphens`,
		"":              `mod.json: the slug "" must be lowercase letters, digits and single hyphens`,
	} {
		_, err := ReadBuild(fstest.MapFS{
			ManifestFile: {Data: []byte(`{"slug": "` + slug + `", "entry": "main.js"}`)},
			"main.js":    {},
		})
		if got := errorText(err); got != want {
			t.Errorf("slug %q: got %q, want %q", slug, got, want)
		}
	}
}

// errorText returns err's text, or empty for nil.
func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
