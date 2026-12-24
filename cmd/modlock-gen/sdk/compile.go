package sdk

import (
	"context"
	"os"
	"path/filepath"

	protoc "github.com/aperturerobotics/go-protoc-wasi"
	"github.com/aperturerobotics/protobuf-go-lite/types/descriptorpb"
	"github.com/pkg/errors"
	"github.com/tetratelabs/wazero"
)

// Compile compiles the schema under root, the repository, into a descriptor set
// that holds its imports and comments. It runs protoc in process.
func Compile(ctx context.Context, root string) (*descriptorpb.FileDescriptorSet, error) {
	// Give the compiler a directory for its output.
	out, err := os.MkdirTemp("", "modlock-gen-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(out)

	// Start the compiler over the repository.
	runtime := wazero.NewRuntime(ctx)
	defer runtime.Close(ctx)
	mounts := wazero.NewFSConfig().WithDirMount(out, "/").WithDirMount(root, "/"+ModulePath)
	compiler, err := protoc.NewProtoc(ctx, runtime, &protoc.Config{FSConfig: mounts, Stderr: os.Stderr})
	if err != nil {
		return nil, err
	}
	defer compiler.Close(ctx)
	if err := compiler.Init(ctx); err != nil {
		return nil, err
	}

	// Compile the services and the messages the script libraries encode.
	args := []string{"protoc", "-I/", "--include_imports", "--include_source_info", "--descriptor_set_out=/set.pb"}
	for _, file := range append([]string{schemaFile}, serviceFiles...) {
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
