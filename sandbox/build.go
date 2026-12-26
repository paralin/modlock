package sandbox

import (
	"io/fs"

	"github.com/paralin/modlock/internal/provide"
	"github.com/paralin/modlock/internal/rules"
	"github.com/paralin/modlock/persist"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// ManifestFile is the manifest's file name in a built mod.
const ManifestFile = "mod.json"

// DataDir is the built mod's directory of the files the mod reads.
const DataDir = "data"

// Build is a built mod as the host reads it.
type Build struct {
	// Manifest is the mod's mod.json.
	Manifest *wasm.Manifest
	// Entry is the file the manifest names: the module of a WebAssembly mod,
	// or the source an interpreter runs.
	Entry []byte
	// Data holds the files the mod ships in its data/ directory.
	Data fs.FS
	// providers are who answers each service, by name.
	providers map[string]provide.Provider
	// fixtures answer the services the manifest names that have a fixture,
	// by service name.
	fixtures map[string]*fixture
	// records keeps the records of the persist service, when the manifest
	// declares record types.
	records *persist.Store
}

// Slug reports whether slug is a valid mod slug, which can name a directory
// of the mod's own on every platform.
func Slug(slug string) error {
	return rules.Slug(slug)
}

// ReadBuild reads the built mod in dist through its manifest.
func ReadBuild(dist fs.FS) (*Build, error) {
	// Read the manifest.
	data, err := fs.ReadFile(dist, ManifestFile)
	if err != nil {
		return nil, errors.Wrap(err, "read mod.json")
	}
	manifest := &wasm.Manifest{}
	if err := manifest.UnmarshalJSON(data); err != nil {
		return nil, errors.Wrap(err, "parse mod.json")
	}

	// Refuse a slug that is not one, since it names the directory of the
	// mod's written files and its records.
	if err := rules.Slug(manifest.GetSlug()); err != nil {
		return nil, errors.Wrap(err, "mod.json")
	}

	// Read the entry it names.
	entry := manifest.GetEntry()
	if !fs.ValidPath(entry) || entry == "." {
		return nil, errors.Errorf("mod.json entry %q is not a file in the mod", entry)
	}
	source, err := fs.ReadFile(dist, entry)
	if err != nil {
		return nil, errors.Wrap(err, "read the entry")
	}
	shipped, err := fs.Sub(dist, DataDir)
	if err != nil {
		return nil, err
	}
	return &Build{Manifest: manifest, Entry: source, Data: shipped}, nil
}

// interpreters names the module that runs each interpreted runtime.
var interpreters = map[wasm.Manifest_Runtime]string{
	wasm.Manifest_RUNTIME_QUICKJS: "quickjs.wasm",
	wasm.Manifest_RUNTIME_LUAU:    "luau.wasm",
	wasm.Manifest_RUNTIME_PYTHON:  "python.wasm",
}

// Interpreter names the module in Modlock's host package that runs an
// interpreted runtime, or is empty for WebAssembly and unknown runtimes.
func Interpreter(runtime wasm.Manifest_Runtime) string {
	return interpreters[runtime]
}
