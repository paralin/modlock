package vpk

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

// TestArchiveReadPrefix verifies that ReadPrefix returns at most maxBytes of a
// stored file, handles zero/oversized limits, and returns an error for missing
// entries.
func TestArchiveReadPrefix(t *testing.T) {
	// Pack a file larger than the prefix cap into a temporary VPK archive.
	payload := bytes.Repeat([]byte("0123456789abcdef"), 1024) // 16 KiB
	var packed bytes.Buffer
	if err := Write(&packed, fstest.MapFS{
		"big.bin": &fstest.MapFile{Data: payload},
	}); err != nil {
		t.Fatal(err)
	}
	vpkPath := filepath.Join(t.TempDir(), "pack.vpk")
	if err := os.WriteFile(vpkPath, packed.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	archive, err := OpenArchive(vpkPath)
	if err != nil {
		t.Fatal(err)
	}

	// Reading a 256-byte prefix returns exactly the leading 256 bytes.
	got, err := archive.ReadPrefix("big.bin", 256)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload[:256]) {
		t.Fatalf("prefix 256 mismatch: len=%d", len(got))
	}

	// Reading with maxBytes exceeding the file size returns the full file.
	full, err := archive.ReadPrefix("big.bin", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(full, payload) {
		t.Fatalf("oversized prefix mismatch: len=%d want=%d", len(full), len(payload))
	}

	// Reading with maxBytes <= 0 returns empty without error.
	empty, err := archive.ReadPrefix("big.bin", 0)
	if err != nil || len(empty) != 0 {
		t.Fatalf("zero prefix: got len=%d err=%v", len(empty), err)
	}

	// Missing entry returns an error.
	if _, err := archive.ReadPrefix("missing.bin", 64); err == nil {
		t.Fatal("expected error for missing file")
	}
}
