package assets

import (
	"cmp"
	"os"
	"path/filepath"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/game"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/source2/panorama"
	"github.com/pkg/errors"
)

// PanoramaCommand compiles and decompiles Panorama interface files.
func PanoramaCommand(out *output.Printer) *cli.Command {
	return &cli.Command{
		Name:  "panorama",
		Usage: "compile and decompile Panorama layouts, scripts and style sheets without Valve's tools",
		Subcommands: []*cli.Command{
			{
				Name:      "compile",
				Usage:     "compile an addon's content directory into its game files",
				ArgsUsage: "DIRECTORY",
				Description: "DIRECTORY holds the addon's sources as the game names them, such as\n" +
					"panorama/layout/menu.xml, panorama/scripts/menu.js and panorama/styles/menu.css.\n" +
					"Each layout, script and style sheet compiles to its .vxml_c, .vjs_c or .vcss_c\n" +
					"resource; other files, such as images already compiled, are kept. The result is\n" +
					"written to --output: an archive when it ends in .vpk, otherwise a directory.",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "output", Aliases: []string{"o"}, Usage: "the archive or directory to write (default: DIRECTORY.vpk)"},
					&cli.StringFlag{Name: "addon", Usage: "the addon name the resources record (default: DIRECTORY's name)"},
				},
				Action: func(c *cli.Context) error {
					if c.NArg() != 1 {
						return errors.New("name the addon's content directory, such as: modlock panorama compile content")
					}
					return compilePanorama(out, filepath.Clean(c.Args().First()), c.String("addon"), c.String("output"))
				},
			},
			{
				Name:      "decompile",
				Usage:     "print a compiled layout as XML, a style sheet as CSS, or a script or vector image as its source",
				ArgsUsage: "FILE",
				Description: "FILE is a .vxml_c, .vcss_c, .vjs_c or .vsvg_c resource. With --archive, FILE names it inside the\n" +
					"archive, as in: modlock panorama decompile --archive pak01_dir.vpk panorama/layout/hud.vxml_c",
				Flags: []cli.Flag{archiveFlag},
				Action: func(c *cli.Context) error {
					// Read the resource and print its source.
					data, err := readInput(c)
					if err != nil {
						return err
					}
					source, err := panorama.DecompileFile(c.Args().First(), data)
					if err != nil {
						return err
					}
					_, err = os.Stdout.Write(source)
					return err
				},
			},
		},
	}
}

// compilePanorama compiles the content directory dir into the archive or
// directory target, recording addon in its resources. Either name may be empty
// to follow dir's own.
func compilePanorama(out *output.Printer, dir, addon, target string) error {
	// Compile the directory.
	files, err := panorama.CompileTree(cmp.Or(addon, filepath.Base(dir)), os.DirFS(dir), game.Stock())
	if err != nil {
		return err
	}

	// Write the archive or the directory.
	target = cmp.Or(target, dir+".vpk")
	if err := writeTree(target, files); err != nil {
		return err
	}
	out.Note("compiled", len(files), "files into", target)
	return nil
}
