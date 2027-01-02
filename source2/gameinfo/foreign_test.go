package gameinfo

import (
	"slices"
	"strings"
	"testing"
)

// TestForeign reads another tools' blocks and mod manager paths in the order
// the file names them, once each, leaving out Modlock's own block.
func TestForeign(t *testing.T) {
	const sample = `// Deadlock Mod Manager - Start
"GameInfo"
{
	FileSystem
	{
		SearchPaths
		{
			Game_Language		citadel_*LANGUAGE*
			// HYPERLINE STARTUP BEGIN
			Game				citadel/hyperline/abc
			Mod					"citadel"
			Write				"citadel"
			// HYPERLINE STARTUP END
			// MODLOCK DEV BEGIN
			Game				citadel/modlock_dev/abc
			Mod					"citadel"
			Write				"citadel"
			// MODLOCK DEV END
			Game				citadel/addons
			Mod					citadel
			Write				citadel
			// HYPERLINE PANORAMA BEGIN
			Game				citadel/hyperline/def
			addonroot			citadel/hyperline_addons
			// HYPERLINE PANORAMA END
			Game				citadel/dmm_localization_default
			Game				citadel
		}
	}
}
// Deadlock Mod Manager - End
`
	for name, source := range map[string]string{
		"lf":   sample,
		"crlf": strings.ReplaceAll(sample, "\n", "\r\n"),
	} {
		t.Run(name, func(t *testing.T) {
			want := []string{"Deadlock Mod Manager", "HYPERLINE STARTUP", "citadel/addons", "HYPERLINE PANORAMA", "citadel/dmm_localization_default"}
			if got := Foreign([]byte(source)); !slices.Equal(got, want) {
				t.Fatalf("Foreign() = %q, want %q", got, want)
			}
		})
	}
}

// TestForeignClean leaves a stock file and a file with only Modlock's block
// without foreign entries.
func TestForeignClean(t *testing.T) {
	if got := Foreign([]byte(stockFile)); len(got) != 0 {
		t.Fatalf("stock file named %q", got)
	}
	mounted, err := Mount([]byte(stockFile), "MODLOCK DEV", "citadel/modlock_dev/abc")
	if err != nil {
		t.Fatal(err)
	}
	if got := Foreign(mounted); len(got) != 0 {
		t.Fatalf("Modlock's own block named %q", got)
	}
}

// TestForeignPaths matches other managers' paths regardless of case, quotes
// and slashes, and still reports comments when the file does not parse.
func TestForeignPaths(t *testing.T) {
	const paths = `"GameInfo"
{
	FileSystem
	{
		SearchPaths
		{
			Game	Citadel\Addons
			Game	"citadel/DMM_Localization_Default"
			Game	citadel/addons
		}
	}
}
`
	want := []string{"citadel/addons", "citadel/dmm_localization_default"}
	if got := Foreign([]byte(paths)); !slices.Equal(got, want) {
		t.Fatalf("Foreign() = %q, want %q", got, want)
	}

	const unfinished = "// HYPERLINE STARTUP BEGIN\n\"unfinished"
	if got := Foreign([]byte(unfinished)); !slices.Equal(got, []string{"HYPERLINE STARTUP"}) {
		t.Fatalf("unfinished file named %q", got)
	}
}
