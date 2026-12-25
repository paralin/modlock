// Package project reads, creates and builds mod source projects. A project is
// a directory with mod.json, whose manifest names the mod and its language;
// building it writes the built mod, a directory modlock-host loads, to the
// project's build directory.
package project

import (
	"bytes"
	"context"
	stdjson "encoding/json"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"

	"github.com/aperturerobotics/fastjson"
	"github.com/aperturerobotics/protobuf-go-lite/json"
	"github.com/paralin/modlock/check"
	"github.com/paralin/modlock/internal/fileretry"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// ManifestFile is the manifest's file name in a project and a built mod.
const ManifestFile = check.ManifestFile

// BuildDir is the built mod's directory within a project.
const BuildDir = "build"

// Version is the Modlock release whose library this program builds mods with.
// The release build of the command line sets it. When it is empty, builds name
// the version of the Modlock module linked into the program, if it has one.
var Version string

// Project is a mod's source directory.
type Project struct {
	// Dir is the project directory.
	Dir string
	// Manifest is the project's mod.json.
	Manifest *wasm.Manifest
	// Stock reads a file from the game's own archive, such as
	// panorama/images/x_png.vtex_c, so the content build records the size of
	// each stock image a style sheet names. Nil builds without the game's
	// files, and such a sheet then records no size for a stock image.
	Stock func(name string) ([]byte, error)
	// Interpreters returns the directory that holds the host's interpreters,
	// such as quickjs.wasm, for the checks that run a release build. Nil runs
	// them only where the QuickJS runtime can be built.
	Interpreters func(ctx context.Context) (string, error)
}

// Open reads the project in dir.
func Open(dir string) (*Project, error) {
	// Read the manifest.
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, errors.Wrap(err, "open the project")
	}
	manifest, err := ReadManifest(dir)
	if err != nil {
		return nil, err
	}

	// Check what the build needs.
	if err := check.Slug(manifest.GetSlug()); err != nil {
		return nil, errors.Wrap(err, "mod.json")
	}
	if err := check.Version(manifest.GetVersion()); err != nil {
		return nil, err
	}
	if err := check.MapName(manifest.GetMap()); err != nil {
		return nil, err
	}
	if manifest.GetLanguage() == wasm.Manifest_LANGUAGE_UNKNOWN {
		return nil, errors.New("mod.json names no language")
	}
	return &Project{Dir: dir, Manifest: manifest}, nil
}

// ReadManifest reads the mod.json in dir, a project or a built mod.
func ReadManifest(dir string) (*wasm.Manifest, error) {
	// Read and parse the file.
	data, err := os.ReadFile(filepath.Join(dir, ManifestFile))
	if err != nil {
		return nil, errors.Wrap(err, "read mod.json")
	}
	manifest := &wasm.Manifest{}
	if err := manifest.UnmarshalJSON(data); err != nil {
		return nil, errors.Wrap(err, "parse mod.json")
	}
	return manifest, nil
}

// Output returns the built mod's directory.
func (p *Project) Output() string {
	return filepath.Join(p.Dir, BuildDir)
}

// WriteManifest writes manifest to path as indented JSON, one field per line,
// with enums by name. It replaces path whole.
func WriteManifest(path string, manifest *wasm.Manifest) error {
	data, err := json.MarshalerConfig{}.Marshal(manifest)
	if err != nil {
		return errors.Wrap(err, "encode mod.json")
	}
	return writeJSON(path, data)
}

// writeBuiltManifest writes the built mod's mod.json: the project's mod.json
// naming the runtime, the entry and this Modlock's version. Fields Modlock does
// not read, such as a store's description of the mod, pass through
// unchanged, so the store a mod publishes to reads them from the built mod.
func (p *Project) writeBuiltManifest(runtime wasm.Manifest_Runtime, entry string) error {
	// Name the runtime, the entry and this Modlock.
	built := p.Manifest.CloneVT()
	built.Language = wasm.Manifest_LANGUAGE_UNKNOWN
	built.Runtime = runtime
	built.Entry = entry
	built.ModlockVersion = modlockVersion()

	// Encode the manifest's fields.
	data, err := json.MarshalerConfig{}.Marshal(built)
	if err != nil {
		return errors.Wrap(err, "encode mod.json")
	}
	fields, err := fastjson.ParseBytes(data)
	if err != nil {
		return errors.Wrap(err, "encode mod.json")
	}

	// Read the project's mod.json.
	source, err := os.ReadFile(filepath.Join(p.Dir, ManifestFile))
	if err != nil {
		return errors.Wrap(err, "read mod.json")
	}
	merged, err := fastjson.ParseBytes(source)
	if err != nil {
		return errors.Wrap(err, "parse mod.json")
	}

	// Lay the fields over it, without its language or a version it claims.
	merged.Del("language")
	merged.Del("modlockVersion")
	object, err := fields.Object()
	if err != nil {
		return errors.Wrap(err, "encode mod.json")
	}
	object.Visit(func(key []byte, value *fastjson.Value) {
		merged.Set(string(key), value)
	})
	return writeJSON(filepath.Join(p.Output(), ManifestFile), merged.MarshalTo(nil))
}

// writeJSON writes data to path indented, one field per line, replacing path
// whole.
func writeJSON(path string, data []byte) error {
	// Indent the data, then replace path.
	var buf bytes.Buffer
	if err := stdjson.Indent(&buf, data, "", "  "); err != nil {
		return errors.Wrap(err, "encode mod.json")
	}
	buf.WriteString("\n")
	return errors.Wrap(fileretry.WriteFile(path, buf.Bytes(), 0o644), "write mod.json")
}

// modlockVersion returns the version a build records, or an empty string from
// a source checkout, whose version says nothing about its library.
func modlockVersion() string {
	if Version != "" {
		return Version
	}
	return linkedVersion()
}

// linkedVersion reads the Modlock version a program such as another publisher's
// command line requires. A replaced module has no version of its own.
var linkedVersion = sync.OnceValue(func() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, dep := range info.Deps {
		if dep.Path == Module && dep.Replace == nil {
			return dep.Version
		}
	}
	return ""
})
