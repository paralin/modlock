// Command modlock-gen generates the sources Modlock keeps in the repository. Run
// it from the repository root:
//
//	modlock-gen sdk           the four mod libraries and the host's dispatch from
//	                          src/wasm/wasm.proto
//	modlock-gen entities      each language's entity classes and console, from the
//	                          game dump in data/dump
//	modlock-gen proto-export  the include paths and build tags of the C++ protobuf
//	                          code
//	modlock-gen all           the three above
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
	"github.com/paralin/modlock/cmd/modlock-gen/entity"
	"github.com/paralin/modlock/cmd/modlock-gen/sdk"
)

// dumpDir is the game dump the entity classes and the console follow.
const dumpDir = "data/dump"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	app := &cli.App{
		Name:  "modlock-gen",
		Usage: "generate the sources Modlock keeps in the repository",
		Commands: []*cli.Command{
			command("sdk", "write the four mod libraries and host dispatch from the schema", writeSDK),
			command("entities", "write the entity classes and the console", writeEntities),
			command("proto-export", "fix the C++ protobuf code's include paths and build tags", exportProto),
			command("all", "run sdk, entities and proto-export", writeSDK, writeEntities, exportProto),
			command("library", "build the TypeScript library a release embeds", buildLibrary),
		},
	}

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

// writeSDK writes the four mod libraries and src/wasm/host_service.gen.h.
func writeSDK(ctx context.Context) error {
	return sdk.Run(ctx)
}

// writeEntities writes the entity classes and console for all four libraries.
func writeEntities(context.Context) error {
	return entity.Run(dumpDir, "js/src", "mod", "luau/modlock", "python/modlock")
}

// exportProto points the C++ protobuf code's includes at the module and keeps it
// out of Go builds.
func exportProto(context.Context) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	processor := protogen.NewPostProcessor(root, filepath.Join(root, "vendor"), "", "github.com/paralin/modlock", nil, false)
	return processor.ProcessAllCppFiles(filepath.Join(root, "src"))
}
