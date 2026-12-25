// Package assets holds the commands that read and write the file formats of
// the game and of a mod's own files.
package assets

import (
	"os"
	"path/filepath"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/source2/vpk"
	"github.com/pkg/errors"
)

// archiveFlag reads an input from inside an archive, such as the game's
// pak01_dir.vpk, instead of from a file.
var archiveFlag = &cli.StringFlag{Name: "archive", Usage: "read the input from inside this `ARCHIVE`, such as Deadlock's game/citadel/pak01_dir.vpk"}

// readInput reads the file named by the first argument, from inside the
// --archive when one is named.
func readInput(c *cli.Context) ([]byte, error) {
	// Read a loose file.
	if c.NArg() != 1 {
		return nil, errors.New("name one file")
	}
	if c.String("archive") == "" {
		return os.ReadFile(c.Args().First())
	}

	// Read it from inside the archive.
	archive, err := vpk.OpenArchive(c.String("archive"))
	if err != nil {
		return nil, err
	}
	return archive.ReadFile(c.Args().First())
}

// writeFile writes data to path, creating its directory.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
