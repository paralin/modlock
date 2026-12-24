package sdk

import (
	"context"
	"os"

	"github.com/pkg/errors"
)

// The handwritten parts of the Luau and Python libraries, which their generated
// modules end with.
const (
	luauLibrary   = "luau/library.luau"
	pythonLibrary = "python/library.py"
)

// Generate compiles the schema in the current directory, the repository root,
// and returns every file of the libraries, the host and the reference by its
// path.
func Generate(ctx context.Context) (map[string][]byte, error) {
	// Read the schema and the handwritten parts.
	set, err := Compile(ctx, ".")
	if err != nil {
		return nil, err
	}
	texts := map[string]string{partsFile: "", luauLibrary: "", pythonLibrary: ""}
	for name := range texts {
		data, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		texts[name] = string(data)
	}
	s, err := NewSchema(set, texts[partsFile])
	if err != nil {
		return nil, err
	}

	// Write each file.
	files := map[string][]byte{}
	for name, write := range map[string]func(*Schema) ([]byte, error){
		"src/wasm/host_service.gen.h":          WriteCpp,
		"mod/host.gen.go":                      WriteGo,
		"js/src/host.gen.ts":                   WriteTypeScript,
		"luau/modlock/init.luau":               func(s *Schema) ([]byte, error) { return WriteLuau(s, texts[luauLibrary]) },
		"python/modlock/__init__.py":           func(s *Schema) ([]byte, error) { return WritePython(s, texts[pythonLibrary]) },
		"docs/content/reference/sdk-types.mdx": WriteReference,
	} {
		if files[name], err = write(s); err != nil {
			return nil, errors.Wrap(err, name)
		}
	}
	return files, nil
}
