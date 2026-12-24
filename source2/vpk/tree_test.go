package vpk

import (
	"bytes"
	"io/fs"
	"slices"
	"testing"
	"testing/fstest"
)

// TestTrees shows an archive as a directory, packs that directory back to the
// same bytes, and leaves a file that is no archive alone.
func TestTrees(t *testing.T) {
	// Pack an archive beside a file that only has an archive's name.
	var archive bytes.Buffer
	if err := Write(&archive, fstest.MapFS{"maps/a.vmap_c": {Data: []byte("map")}, "readme": {Data: []byte("root")}}); err != nil {
		t.Fatal(err)
	}
	tree := fstest.MapFS{"mods/a.vpk": {Data: archive.Bytes()}, "mods/broken.vpk": {Data: []byte("text")}}

	// Walk through the archive as a directory.
	unpacked := Unpacked(tree)
	var got []string
	err := fs.WalkDir(unpacked, ".", func(name string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			got = append(got, name)
		}
		return err
	})
	if err != nil || !slices.Equal(got, []string{"mods/a.vpk/maps/a.vmap_c", "mods/a.vpk/readme", "mods/broken.vpk"}) {
		t.Fatalf("walked %v: %v", got, err)
	}
	if body, err := fs.ReadFile(unpacked, "mods/a.vpk/maps/a.vmap_c"); err != nil || string(body) != "map" {
		t.Fatalf("read %q: %v", body, err)
	}

	// Pack it again, with the size it announces.
	packed := Packed(unpacked)
	body, err := fs.ReadFile(packed, "mods/a.vpk")
	if err != nil || !bytes.Equal(body, archive.Bytes()) {
		t.Fatalf("the archive packs to %d other bytes: %v", len(body), err)
	}
	if stat, err := fs.Stat(packed, "mods/a.vpk"); err != nil || stat.Size() != int64(len(body)) || stat.IsDir() {
		t.Fatalf("the archive shows as %v: %v", stat, err)
	}
}
