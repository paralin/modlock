package toolchain

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// writeTarGz writes a gzipped tar archive holding a directory, two regular
// files and a symbolic link, and returns its path.
func writeTarGz(t *testing.T) string {
	// Open a gzip stream into a new archive file.
	t.Helper()
	archive := filepath.Join(t.TempDir(), "archive.tar.gz")
	file, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	compressed := gzip.NewWriter(file)
	writer := tar.NewWriter(compressed)
	for _, header := range []*tar.Header{
		{Name: "bin/", Typeflag: tar.TypeDir, Mode: 0o755},
		{Name: "./bin/tool", Typeflag: tar.TypeReg, Mode: 0o755, Size: 4},
		{Name: "bin/link", Typeflag: tar.TypeSymlink, Linkname: "tool"},
		{Name: "readme", Typeflag: tar.TypeReg, Mode: 0o644, Size: 4},
	} {
		if err := writer.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if header.Size != 0 {
			if _, err := writer.Write([]byte("data")); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, closer := range []io.Closer{writer, compressed, file} {
		if err := closer.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return archive
}

// TestArchive downloads a pinned gzipped tar archive, checks its SHA-256 sum,
// and unpacks only the files under its prefix.
func TestArchive(t *testing.T) {
	// Serve an archive.
	data, err := os.ReadFile(writeTarGz(t))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(data)
	}))
	defer server.Close()

	// The pinned archive's files land below the prefix with their modes.
	dir := filepath.Join(t.TempDir(), "tool")
	archive := Archive{URL: server.URL, Sum: hex.EncodeToString(sum[:]), Prefix: "bin/"}
	if err := archive.Unpack(t.Context(), filepath.Join(t.TempDir(), "ok.tar.gz"), dir); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "tool")); err != nil || string(data) != "data" {
		t.Errorf("unpacked tool = %q, %v", data, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Errorf("unpacked %v, %v; want the tool alone", entries, err)
	}

	// An archive that changed is not unpacked.
	changed := filepath.Join(t.TempDir(), "tool")
	wrong := Archive{URL: server.URL, Sum: hex.EncodeToString(make([]byte, sha256.Size)), Prefix: "bin/"}
	if err := wrong.Unpack(t.Context(), filepath.Join(t.TempDir(), "bad.tar.gz"), changed); err == nil {
		t.Error("unpacked an archive with another checksum")
	}
	if _, err := os.Stat(changed); err == nil {
		t.Error("an archive with another checksum left files")
	}
}
