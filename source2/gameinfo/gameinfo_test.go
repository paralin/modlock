package gameinfo

import (
	"bytes"
	"strings"
	"testing"
)

// stockFile is the shape of Deadlock's own gameinfo.gi, with its CRLF line
// endings.
var stockFile = strings.ReplaceAll(`"GameInfo"
{
	FileSystem
	{
		SearchPaths
		{
			Game_Language		citadel_*LANGUAGE*
			Game				citadel
			Game				core
		}
	}
}
`, "\n", "\r\n")

// TestMount mounts and unmounts a block beside the stock paths and beside
// another tool's block.
func TestMount(t *testing.T) {
	// A block ahead of the stock path names the roles it takes from it, in
	// the file's line endings, and its removal restores every byte.
	source := []byte(stockFile)
	mounted, err := Mount(source, "MODLOCK DEV", "citadel/modlock_dev")
	if err != nil {
		t.Fatal(err)
	}
	want := "\t\t\tGame_Language\t\tcitadel_*LANGUAGE*\r\n\t\t\t// MODLOCK DEV BEGIN\r\n\t\t\tGame\t\t\tcitadel/modlock_dev\r\n\t\t\tMod\t\t\t\"citadel\"\r\n\t\t\tWrite\t\t\t\"citadel\"\r\n\t\t\t// MODLOCK DEV END\r\n\t\t\tGame\t\t\t\tcitadel\r\n"
	if !bytes.Contains(mounted, []byte(want)) {
		t.Fatalf("mounted:\n%s", mounted)
	}
	if again, err := Mount(mounted, "MODLOCK DEV", "citadel/modlock_dev"); err != nil || !bytes.Equal(again, mounted) {
		t.Fatalf("a second mount changed the file: %v\n%s", err, again)
	}
	if restored, err := Unmount(mounted, "MODLOCK DEV"); err != nil || !bytes.Equal(restored, source) {
		t.Fatalf("unmount left:\n%s\n%v", restored, err)
	}

	// Beside another tool's block, a block goes ahead of its markers and
	// names the same roles, so either block can leave first, and each
	// removal keeps the other block.
	other, err := Mount(source, "HYPERLINE PANORAMA", "citadel/hyperline/ab")
	if err != nil {
		t.Fatal(err)
	}
	both, err := Mount(other, "MODLOCK DEV", "citadel/modlock_dev")
	if err != nil {
		t.Fatal(err)
	}
	hyperline, modlock := bytes.Index(both, []byte("citadel/hyperline/ab")), bytes.Index(both, []byte("citadel/modlock_dev"))
	if modlock < 0 || hyperline < modlock || !bytes.Contains(both, []byte("// MODLOCK DEV END\r\n\t\t\t// HYPERLINE PANORAMA BEGIN")) || bytes.Count(both, []byte("Mod\t\t\t\"citadel\"")) != 2 {
		t.Fatalf("both:\n%s", both)
	}
	if restored, err := Unmount(both, "MODLOCK DEV"); err != nil || !bytes.Equal(restored, other) {
		t.Fatalf("unmount left:\n%s\n%v", restored, err)
	}
}

// TestModPaths mounts a block into files whose first Game path is a mod folder.
// A dedicated server reads its default key bindings from the Mod paths, so the
// game's own directory has to be one of them.
func TestModPaths(t *testing.T) {
	const stock = "\t\t\tGame\t\t\t\tcitadel\r\n"
	for _, test := range []struct {
		// name says what the file holds ahead of the game's own path.
		name string
		// ahead are those lines.
		ahead string
		// roles are the lines the block names.
		roles string
	}{
		{"a mod folder", "Game citadel/addons", `Mod "citadel/addons",Mod "citadel",Write "citadel/addons"`},
		{"a mod folder with a backslash", `Game Citadel\addons`, `Mod "Citadel\addons",Mod "citadel",Write "Citadel\addons"`},
		{"a mod folder and the roles", "Game citadel/addons,Mod citadel,Write citadel", `Mod "citadel",Write "citadel"`},
		{"a mod folder that is one Mod path of two", "Game citadel/addons,Mod citadel/addons,Mod citadel", `Mod "citadel/addons",Mod "citadel",Write "citadel/addons"`},
		{"a folder beside the game's", "Game citadel_mods", `Mod "citadel_mods",Write "citadel_mods"`},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Mount the block, and compare the lines after its own path.
			source := strings.Replace(stockFile, stock, "\t\t\t"+strings.ReplaceAll(test.ahead, ",", "\r\n\t\t\t")+"\r\n"+stock, 1)
			mounted, err := Mount([]byte(source), "MODLOCK DEV", "citadel/modlock_dev")
			if err != nil {
				t.Fatal(err)
			}
			_, block, _ := strings.Cut(string(mounted), "citadel/modlock_dev\r\n")
			block, _, _ = strings.Cut(block, "\r\n\t\t\t// MODLOCK DEV END")
			if roles := strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(block), "\r\n\t\t\t", ","), "\t\t\t", " "); roles != test.roles {
				t.Errorf("the block names %s, want %s", roles, test.roles)
			}

			// Removing it restores every byte.
			if restored, err := Unmount(mounted, "MODLOCK DEV"); err != nil || string(restored) != source {
				t.Errorf("unmount left:\n%s\n%v", restored, err)
			}
		})
	}
}

// TestSharedLine removes and replaces a block another program rewrote with
// several of its entries, or its closing marker, on one line. The line goes
// once and every line after the block stays.
func TestSharedLine(t *testing.T) {
	// Mount the block the other program starts from.
	source := []byte(stockFile)
	paths := []string{"citadel/modlock_dev", "citadel/addons/modlock_dev_shared_content"}
	mounted, err := Mount(source, "MODLOCK DEV", paths...)
	if err != nil {
		t.Fatal(err)
	}

	// Join each line of the block that starts with one of these words to the
	// line before it. The last line is longer than the rest of the file.
	second := "Game\t\t\t" + paths[1]
	for _, joined := range [][]string{
		{"Mod\t"},
		{"Mod\t", "Write\t"},
		{"// MODLOCK DEV END"},
		{second, "Mod\t", "Write\t", "// MODLOCK DEV END"},
	} {
		rewritten := string(mounted)
		for _, word := range joined {
			rewritten = strings.Replace(rewritten, "\r\n\t\t\t"+word, " "+word, 1)
		}
		if strings.Count(rewritten, "\n") != bytes.Count(mounted, []byte("\n"))-len(joined) {
			t.Fatalf("%q joined no line:\n%s", joined, rewritten)
		}

		// Removing it restores the file, and mounting again writes the block
		// a line for each entry.
		if restored, err := Unmount([]byte(rewritten), "MODLOCK DEV"); err != nil || !bytes.Equal(restored, source) {
			t.Errorf("unmount with %q joined left:\n%s\n%v", joined, restored, err)
		}
		if again, err := Mount([]byte(rewritten), "MODLOCK DEV", paths...); err != nil || !bytes.Equal(again, mounted) {
			t.Errorf("mount with %q joined wrote:\n%s\n%v", joined, again, err)
		}
	}
}

// TestCondition removes every entry of a block when any of them ends in a
// [condition], and keeps another program's entry that has one.
func TestCondition(t *testing.T) {
	// Mount the block another program starts from.
	source := []byte(stockFile)
	paths := []string{"citadel/modlock_dev", "citadel/addons/modlock_dev_shared_content"}
	mounted, err := Mount(source, "MODLOCK DEV", paths...)
	if err != nil {
		t.Fatal(err)
	}

	// Put a condition after each entry in turn.
	entries := []string{paths[0], paths[1], "Mod\t\t\t\"citadel\"", "Write\t\t\t\"citadel\""}
	for _, condition := range []string{"[$WIN64]", "[! $LINUX]", "[$WIN64 || $LINUX]"} {
		for _, entry := range entries {
			rewritten := strings.Replace(string(mounted), entry, entry+" "+condition, 1)
			if restored, err := Unmount([]byte(rewritten), "MODLOCK DEV"); err != nil || !bytes.Equal(restored, source) {
				t.Errorf("unmount with %s after %q left:\n%s\n%v", condition, entry, restored, err)
			}
			if again, err := Mount([]byte(rewritten), "MODLOCK DEV", paths...); err != nil || !bytes.Equal(again, mounted) {
				t.Errorf("mount with %s after %q wrote:\n%s\n%v", condition, entry, again, err)
			}
		}
	}

	// Another program's entry stays where the block was.
	const begin, stock = "// MODLOCK DEV BEGIN", "\r\n\t\t\tGame\t\t\t\tcitadel\r\n"
	const other = "\r\n\t\t\tAddonRoot\t\tcitadel_addons [$WIN64]"
	shared := strings.Replace(string(mounted), begin, begin+other, 1)
	want := strings.Replace(stockFile, stock, other+stock, 1)
	if restored, err := Unmount([]byte(shared), "MODLOCK DEV"); err != nil || string(restored) != want {
		t.Errorf("unmount beside another program's entry left:\n%s\n%v", restored, err)
	}
}
