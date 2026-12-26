package main

import (
	"os"
	"testing"
)

// useProject creates a temporary project directory with files and chdirs into it.
func useProject(t *testing.T, files map[string]string) {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		writeTestFile(t, dir+"/"+name, content)
	}
	t.Chdir(dir)
}

// contents returns the text of path, failing the test if it cannot be read.
func contents(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
