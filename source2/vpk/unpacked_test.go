package vpk

import (
	"bytes"
	"encoding/binary"
	"io/fs"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// TestUnpacked lists and reads an archive as a directory.
func TestUnpacked(t *testing.T) {
	// Pack files at several depths, beside a loose file.
	var packed bytes.Buffer
	err := Write(&packed, fstest.MapFS{
		"readme":              {Data: []byte("root")},
		"maps/a.vmap_c":       {Data: []byte("map")},
		"maps/a/ents.vents_c": {Data: []byte("ents")},
		"maps/a/lm/b.vtex_c":  {},
	})
	if err != nil {
		t.Fatal(err)
	}
	tree := Unpacked(fstest.MapFS{"addons/x.vpk": {Data: packed.Bytes()}, "mod.json": {Data: []byte("{}")}})

	info, err := fs.Stat(tree, "addons/x.vpk")
	if err != nil || !info.IsDir() {
		t.Fatalf("the archive shows as %v, %v", info, err)
	}
	if data, err := fs.ReadFile(tree, "addons/x.vpk/maps/a/ents.vents_c"); err != nil || string(data) != "ents" {
		t.Fatalf("read %q, %v", data, err)
	}

	// Check the archive's own tree against the contract of a file system.
	inner, err := fs.Sub(tree, "addons/x.vpk")
	if err != nil {
		t.Fatal(err)
	}
	if err := fstest.TestFS(inner, "readme", "maps/a.vmap_c", "maps/a/ents.vents_c", "maps/a/lm/b.vtex_c"); err != nil {
		t.Fatal(err)
	}
}

// TestUnpackedFolders walks an archive of many folders in time close to
// proportional to them, and keeps one with too many as a file.
func TestUnpackedFolders(t *testing.T) {
	// Walk one file in each of 60,000 folders, 200 to a parent. Reading every
	// file for each folder would take minutes.
	const count = 60_000
	folder := func(i int) string { return strconv.Itoa(i/200) + "/" + strconv.Itoa(i) }
	tree := Unpacked(fstest.MapFS{"x.vpk": {Data: foldersArchive(count, folder)}})
	found, deadline := 0, time.Now().Add(20*time.Second)
	err := fs.WalkDir(tree, ".", func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if time.Now().After(deadline) {
			return fs.SkipAll
		}
		found++
		return nil
	})
	if err != nil || found != count {
		t.Fatalf("walked %d of %d files: %v", found, count, err)
	}

	// Folders many to a file count too.
	deep := func(i int) string { return strconv.Itoa(i) + strings.Repeat("/a", 400) }
	tree = Unpacked(fstest.MapFS{"x.vpk": {Data: foldersArchive(maxFolders/400+1, deep)}})
	if info, err := fs.Stat(tree, "x.vpk"); err != nil || info.IsDir() {
		t.Fatalf("an archive past the folder limit shows as %v, %v", info, err)
	}
}

// TestPathsRefusesLongNames refuses a directory whose files would each repeat
// one long path.
func TestPathsRefusesLongNames(t *testing.T) {
	for length, want := range map[int]bool{200: true, maxName: false} {
		archive := foldersArchive(1, func(int) string { return strings.Repeat("a", length) })
		if _, err := Paths(bytes.NewReader(archive)); (err == nil) != want {
			t.Errorf("a folder name of %d bytes read with %v", length, err)
		}
	}
}

// foldersArchive packs an archive of count empty files, the i-th alone in
// folder(i).
func foldersArchive(count int, folder func(i int) string) []byte {
	// Write the directory: one extension, then each folder and its record.
	var tree bytes.Buffer
	tree.WriteString("bin\x00")
	var record [18]byte
	binary.LittleEndian.PutUint16(record[6:], embedded)
	binary.LittleEndian.PutUint16(record[16:], 0xffff)
	for i := range count {
		tree.WriteString(folder(i) + "\x00f\x00")
		tree.Write(record[:])
		tree.WriteByte(0)
	}
	tree.WriteString("\x00\x00")

	// Pack the header and the directory.
	archive := binary.LittleEndian.AppendUint32(nil, signature)
	archive = binary.LittleEndian.AppendUint32(archive, 1)
	archive = binary.LittleEndian.AppendUint32(archive, uint32(tree.Len()))
	return append(archive, tree.Bytes()...)
}
