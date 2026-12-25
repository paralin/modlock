package assets

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/source2/panorama"
	"github.com/paralin/modlock/source2/vpk"
	"github.com/pkg/errors"
)

// VPKCommand packs, lists and unpacks Valve archives.
func VPKCommand(out *output.Printer) *cli.Command {
	return &cli.Command{
		Name:  "vpk",
		Usage: "pack, list and unpack Valve archives",
		Subcommands: []*cli.Command{
			{
				Name:      "pack",
				Usage:     "pack a directory into an archive the game mounts",
				ArgsUsage: "DIRECTORY ARCHIVE",
				Description: "Equal directories pack to equal bytes: files are ordered by extension,\n" +
					"directory and name, and stored in the archive's own file.",
				Action: func(c *cli.Context) error {
					if c.NArg() != 2 {
						return errors.New("name the directory and the archive, such as: modlock vpk pack game pak01_dir.vpk")
					}
					if err := writeArchive(c.Args().Get(1), os.DirFS(c.Args().First())); err != nil {
						return err
					}
					out.Note("packed", c.Args().Get(1))
					return nil
				},
			},
			{
				Name:      "list",
				Usage:     "list an archive's files and their sizes",
				ArgsUsage: "ARCHIVE",
				Action: func(c *cli.Context) error {
					if c.NArg() < 1 {
						return errors.New("name the archive")
					}
					return list(c.Args().First())
				},
			},
			{
				Name:      "unpack",
				Usage:     "write an archive's files, or the files under the paths named, into a directory",
				ArgsUsage: "ARCHIVE DIRECTORY [PATH...]",
				Description: "ARCHIVE may be a directory of numbered parts, such as Deadlock's\n" +
					"game/citadel/pak01_dir.vpk. Each PATH names a file or a directory inside it,\n" +
					"such as panorama/layout.\n\n" +
					"With --decompile, each Panorama layout, style sheet and script is written as\n" +
					"the source modlock panorama compile builds it from, such as hud.xml for\n" +
					"hud.vxml_c, and each texture also as a PNG beside it, such as icon_png.png\n" +
					"beside icon_png.vtex_c, to read an addon's interface and look at its art.",
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: "decompile", Usage: "write Panorama sources in place of their compiled resources, and a PNG beside each texture"},
				},
				Action: func(c *cli.Context) error {
					if c.NArg() < 2 {
						return errors.New("name the archive and a directory, such as: modlock vpk unpack pak01_dir.vpk out panorama/layout")
					}
					return unpack(out, c.Args().First(), c.Args().Get(1), c.Args().Slice()[2:], c.Bool("decompile"))
				},
			},
		},
	}
}

// list prints the size and name of each file of the archive at path.
func list(path string) error {
	archive, err := vpk.OpenArchive(path)
	if err != nil {
		return err
	}
	for _, name := range archive.Names() {
		size, _ := archive.Size(name)
		fmt.Printf("%10d  %s\n", size, name)
	}
	return nil
}

// unpack writes the files of the archive at path into dir: those under paths,
// or all of them when it is empty. With decompile it writes sources as
// unpackFile does.
func unpack(out *output.Printer, path, dir string, paths []string, decompile bool) error {
	// Open the archive and choose its files.
	archive, err := vpk.OpenArchive(path)
	if err != nil {
		return err
	}
	var chosen []string
	for _, name := range archive.Names() {
		if len(paths) == 0 || underAny(name, paths) {
			chosen = append(chosen, name)
		}
	}
	if len(chosen) == 0 {
		return errors.Errorf("%s holds nothing under %s", path, strings.Join(paths, ", "))
	}

	// Write each one.
	for _, name := range chosen {
		data, err := archive.ReadFile(name)
		if err != nil {
			return err
		}
		if err := unpackFile(out, dir, name, data, decompile); err != nil {
			return err
		}
	}
	out.Note("unpacked", len(chosen), "files into", dir)
	return nil
}

// unpackFile writes an archive's file name, which holds data, into dir. With
// decompile it writes a Panorama resource as its source, and a PNG beside a
// texture. A texture that cannot be decoded keeps only its compiled file.
func unpackFile(out *output.Printer, dir, name string, data []byte, decompile bool) error {
	// Take a Panorama resource's source in its place.
	if source, ok := panorama.Source(name); ok && decompile {
		decompiled, err := panorama.DecompileFile(name, data)
		if err != nil {
			return errors.Wrap(err, name)
		}
		name, data = source, decompiled
	}

	// Write a texture's image beside it.
	if image, ok := strings.CutSuffix(name, ".vtex_c"); ok && decompile {
		if err := writePNG(filepath.Join(dir, filepath.FromSlash(image+".png")), data); err != nil {
			out.Note("kept", name, "compiled:", err)
		}
	}
	return writeFile(filepath.Join(dir, filepath.FromSlash(name)), data)
}

// underAny reports whether name is one of paths or inside one of them.
func underAny(name string, paths []string) bool {
	for _, p := range paths {
		p = strings.Trim(strings.ToLower(filepath.ToSlash(p)), "/")
		if name == p || strings.HasPrefix(name, p+"/") {
			return true
		}
	}
	return false
}

// writeTree writes files as an archive when output ends in .vpk, otherwise
// into the directory output.
func writeTree(output string, files fs.FS) error {
	if strings.HasSuffix(output, ".vpk") {
		return writeArchive(output, files)
	}
	return fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		return writeFile(filepath.Join(output, filepath.FromSlash(name)), data)
	})
}

// writeArchive packs files into the archive at path.
func writeArchive(path string, files fs.FS) error {
	var packed bytes.Buffer
	if err := vpk.Write(&packed, files); err != nil {
		return err
	}
	return writeFile(path, packed.Bytes())
}
