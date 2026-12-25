package assets

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/resource"
	"github.com/pkg/errors"
)

// KV3Command prints a compiled resource's KeyValues3 data as JSON.
func KV3Command() *cli.Command {
	return &cli.Command{
		Name:      "kv3",
		Usage:     "print the KeyValues3 data of a compiled resource as JSON",
		ArgsUsage: "FILE",
		Description: "FILE is a compiled resource, such as a .vxml_c layout or a .vdata_c file, or bare\n" +
			"binary KeyValues3. Without --block, the first block holding KeyValues3 prints,\n" +
			"ahead of RED2, the compiler's record of its inputs; --blocks lists them all.",
		Flags: []cli.Flag{
			archiveFlag,
			&cli.StringFlag{Name: "block", Usage: "the block to print, such as DATA, LaCo or RED2"},
			&cli.BoolFlag{Name: "blocks", Usage: "list the resource's blocks instead"},
		},
		Action: func(c *cli.Context) error {
			// Read the input, and list its blocks when asked.
			data, err := readInput(c)
			if err != nil {
				return err
			}
			if c.Bool("blocks") {
				blocks, err := resource.Read(data)
				if err != nil {
					return err
				}
				for _, block := range blocks {
					fmt.Printf("%s %8d\n", block.Tag, len(block.Data))
				}
				return nil
			}

			// Print its data, or the block asked for.
			value, err := kv3.DecodeResource(data, c.String("block"))
			if err != nil {
				return errors.Wrap(err, "list the blocks with --blocks")
			}
			return printJSON(value)
		},
	}
}

// printJSON prints value as indented JSON.
func printJSON(value any) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}
