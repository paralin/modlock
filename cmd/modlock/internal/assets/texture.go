package assets

import (
	"bytes"
	"fmt"
	"image/png"
	"path"
	"path/filepath"
	"strings"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/source2/texture"
)

// TextureCommand describes a compiled texture and decodes it to a PNG.
func TextureCommand(out *output.Printer) *cli.Command {
	return &cli.Command{
		Name:      "texture",
		Usage:     "describe a compiled texture and write its image as a PNG",
		ArgsUsage: "FILE",
		Description: "FILE is a .vtex_c resource. The PNG holds its largest mip, the first face of a\n" +
			"cube map, cropped to the size it was made at. DXT1, DXT5, BC4, BC5, BC7, RGBA8888\n" +
			"and BGRA8888 decode; BC6H, which holds HDR color, does not. With --archive,\n" +
			"FILE names it inside the archive, as in:\n" +
			"modlock texture --archive pak01_dir.vpk panorama/images/hud/icon_png.vtex_c",
		Flags: []cli.Flag{
			archiveFlag,
			&cli.StringFlag{Name: "output", Aliases: []string{"o"}, Usage: "the PNG to write (default: FILE's name with .png, in this directory)"},
		},
		Action: func(c *cli.Context) error {
			// Read the texture and describe it.
			data, err := readInput(c)
			if err != nil {
				return err
			}
			t, err := texture.Read(data)
			if err != nil {
				return err
			}
			out.Note(fmt.Sprintf("%s %dx%d, %d mips", t.Format, t.Width, t.Height, t.Mips))

			// Write its image.
			target := c.String("output")
			if target == "" {
				target = strings.TrimSuffix(path.Base(filepath.ToSlash(c.Args().First())), ".vtex_c") + ".png"
			}
			if err := writePNG(target, data); err != nil {
				return err
			}
			out.Note("wrote", target)
			return nil
		},
	}
}

// writePNG decodes a compiled texture and writes its image to path as a PNG.
func writePNG(path string, compiled []byte) error {
	// Decode the texture.
	t, err := texture.Read(compiled)
	if err != nil {
		return err
	}
	img, err := t.Image()
	if err != nil {
		return err
	}

	// Encode and write it.
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		return err
	}
	return writeFile(path, encoded.Bytes())
}
