package schema

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	protoc "github.com/aperturerobotics/go-protoc-wasi"
	"github.com/aperturerobotics/protobuf-go-lite/types/descriptorpb"
	"github.com/pkg/errors"
	"github.com/tetratelabs/wazero"
)

// Compile compiles the schema under root, the repository, into a descriptor set
// that holds its imports, comments and options. It runs protoc in process.
func Compile(ctx context.Context, root string) (*descriptorpb.FileDescriptorSet, error) {
	// Give the compiler a directory for its output.
	out, err := os.MkdirTemp("", "modlock-gen-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(out)

	// Mount the repository under its module path, as its schemas import each
	// other, beside the standard schemas.
	standard, err := standardSchemas(ctx, root)
	if err != nil {
		return nil, err
	}
	mounts := wazero.NewFSConfig().WithDirMount(out, "/").WithDirMount(root, "/"+ModulePath).WithReadOnlyDirMount(standard, "/include")

	// Start the compiler over the mounts.
	runtime := wazero.NewRuntime(ctx)
	defer runtime.Close(ctx)
	compiler, err := protoc.NewProtoc(ctx, runtime, &protoc.Config{FSConfig: mounts, Stderr: os.Stderr})
	if err != nil {
		return nil, err
	}
	defer compiler.Close(ctx)
	if err := compiler.Init(ctx); err != nil {
		return nil, err
	}

	// Keep the options, which protoc drops from a set by default.
	args := []string{"protoc", "-I/", "-I/include", "--include_imports", "--include_source_info", "--retain_options", "--descriptor_set_out=/set.pb"}
	for _, file := range sources {
		args = append(args, "/"+ModulePath+"/"+file)
	}
	code, err := compiler.Run(ctx, args)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, errors.Errorf("protoc exited with %d", code)
	}

	// Decode the descriptors.
	data, err := os.ReadFile(filepath.Join(out, "set.pb"))
	if err != nil {
		return nil, err
	}
	set := &descriptorpb.FileDescriptorSet{}
	return set, set.UnmarshalVT(data)
}

// standardSchemas returns the directory that holds google/protobuf, whose
// descriptor.proto the options extend, in the module go.mod names.
func standardSchemas(ctx context.Context, root string) (string, error) {
	// Ignore a vendor directory, which a module's directory is not listed from.
	list := exec.CommandContext(ctx, "go", "list", "-mod=readonly", "-m", "-f", "{{.Dir}}", "github.com/aperturerobotics/protobuf")
	list.Dir, list.Stderr = root, os.Stderr
	dir, err := list.Output()
	if err != nil {
		return "", errors.Wrap(err, "find the standard schemas")
	}
	return filepath.Join(strings.TrimSpace(string(dir)), "src"), nil
}
