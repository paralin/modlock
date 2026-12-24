// Command modlock-gen generates the sources Modlock keeps in the repository. Run
// it from the repository root:
//
//	modlock-gen sdk           what the host, the renderer, the command line and
//	                          each language's mod library take from the schema in
//	                          src/wasm and cmd/modlock-gen/schema, and the SDK
//	                          type reference
//	modlock-gen entities      each language's entity classes and console, from the
//	                          game dump in data/dump
//	modlock-gen proto-export  the include paths and build tags of the C++ protobuf
//	                          code under src
//	modlock-gen all           the three above
//	modlock-gen items <dir>   the shop's items, from an extracted copy of the
//	                          game's files, such as a GameTracking-Deadlock checkout
//	modlock-gen library       the built TypeScript library in js/built, which a
//	                          release build embeds; it needs the build tag library
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/aperturerobotics/cli"
	"github.com/aperturerobotics/common/protogen"
	"github.com/paralin/modlock/cmd/modlock-gen/emit"
	"github.com/paralin/modlock/cmd/modlock-gen/entity"
	"github.com/paralin/modlock/cmd/modlock-gen/items"
	"github.com/paralin/modlock/cmd/modlock-gen/schema"
	"github.com/pkg/errors"
)

// dumpDir is the game dump the entity classes and the console follow.
const dumpDir = "data/dump"

// main runs one command until it finishes or an interrupt stops it.
func main() {
	// Stop on Ctrl-C.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	// Name the commands.
	app := &cli.App{
		Name:  "modlock-gen",
		Usage: "generate the sources Modlock keeps in the repository",
		Commands: []*cli.Command{
			command("sdk", "write what each program takes from the schema", writeSDK),
			command("entities", "write the entity classes and the console", writeEntities),
			command("proto-export", "fix the C++ protobuf code's include paths and build tags", exportProto),
			command("all", "run sdk, entities and proto-export", writeSDK, writeEntities, exportProto),
			command("library", "build the TypeScript library a release embeds", buildLibrary),
			{Name: "items", Usage: "write the shop's items from the game's files", ArgsUsage: "<game-files>", Action: writeItems},
		},
	}

	// Run the one the arguments name.
	if err := app.RunContext(ctx, os.Args); err != nil {
		fmt.Fprintln(os.Stderr, "modlock-gen:", err)
		os.Exit(1)
	}
}

// command returns the command name, which runs steps in order.
func command(name, usage string, steps ...func(context.Context) error) *cli.Command {
	return &cli.Command{Name: name, Usage: usage, Action: func(c *cli.Context) error {
		for _, step := range steps {
			if err := step(c.Context); err != nil {
				return err
			}
		}
		return nil
	}}
}

// writeSDK writes what each program takes from the schema.
func writeSDK(ctx context.Context) error {
	files, err := emit.Generate(ctx)
	if err != nil {
		return err
	}
	return writeFiles(files)
}

// writeEntities writes the entity classes and the console.
func writeEntities(context.Context) error {
	// Read the dump.
	game, err := entity.Read(dumpDir)
	if err != nil {
		return err
	}

	// Write the libraries' files.
	files, err := game.Files()
	if err != nil {
		return err
	}
	return writeFiles(files)
}

// writeItems writes the item table from the game files the argument names.
func writeItems(c *cli.Context) error {
	if c.Args().Len() != 1 {
		return errors.New("items takes one directory of extracted game files")
	}
	table, err := items.Generate(c.Args().First())
	if err != nil {
		return err
	}
	return writeFiles(map[string][]byte{items.Path: table})
}

// exportProto points the C++ protobuf code's includes at the module and keeps it
// out of Go builds.
func exportProto(context.Context) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	processor := protogen.NewPostProcessor(root, filepath.Join(root, "vendor"), "", schema.ModulePath, nil, false)
	return processor.ProcessAllCppFiles(filepath.Join(root, "src"))
}

// writeFiles writes each file at its slash path under the repository root.
func writeFiles(files map[string][]byte) error {
	for name, data := range files {
		path := filepath.FromSlash(name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}
