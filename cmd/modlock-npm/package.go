package main

import (
	"encoding/json"
	"maps"
	"os"
	"path"
	"path/filepath"
)

// npmPackage is one npm package of the release.
type npmPackage struct {
	// name is the package's name without its scope, and its directory's.
	name string
	// description is the line npm shows beside the name.
	description string
	// fields are package.json's fields besides those every package has.
	fields map[string]any
	// files holds each file's contents by its slash path in the package. The
	// files in bin are commands, which stay executable.
	files map[string][]byte
}

// scoped returns the package's whole name.
func (p *npmPackage) scoped() string {
	return "@modlock/" + p.name
}

// write writes the package at version to its directory under out.
func (p *npmPackage) write(out, version string) error {
	// Describe it, with the fields every package has.
	manifest := map[string]any{
		"name":        p.scoped(),
		"version":     version,
		"description": p.description,
		"license":     "MIT",
		"repository":  map[string]string{"type": "git", "url": "git+https://github.com/paralin/modlock.git"},
	}
	maps.Copy(manifest, p.fields)
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}

	// Write the manifest beside the package's files.
	files := maps.Clone(p.files)
	files["package.json"] = append(data, '\n')
	for name, data := range files {
		file := filepath.Join(out, p.name, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if path.Dir(name) == "bin" {
			mode = 0o755
		}
		if err := os.WriteFile(file, data, mode); err != nil {
			return err
		}
	}
	return nil
}
