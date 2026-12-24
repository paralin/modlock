package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/check"
	"github.com/pkg/errors"
)

// localesCommand returns the `modlock locales` tool command for checking,
// scaffolding, and syncing optional locales/*.json catalogs.
func localesCommand(out *printer) *cli.Command {
	return &cli.Command{
		Name:  "locales",
		Usage: "check, initialize, or sync optional locales/*.json translation catalogs",
		Subcommands: []*cli.Command{
			{
				Name:      "check",
				Usage:     "validate locales/*.json and report missing, extra, or mismatched keys",
				ArgsUsage: "[dir]",
				Flags: []cli.Flag{
					&cli.BoolFlag{
						Name:  "strict",
						Usage: "fail when any non-en locale is missing keys present in en.json",
					},
				},
				Action: func(c *cli.Context) error {
					dir := "."
					if c.NArg() > 0 {
						dir = c.Args().First()
					}
					return runLocalesCheck(dir, c.Bool("strict"), out.stdout)
				},
			},
			{
				Name:      "init",
				Usage:     "create locales/<tag>.json from locales/en.json",
				ArgsUsage: "<tag> [dir]",
				Flags: []cli.Flag{
					&cli.BoolFlag{
						Name:  "force",
						Usage: "overwrite an existing locales/<tag>.json file",
					},
				},
				Action: func(c *cli.Context) error {
					tag, dir, err := localeArgs(c, "init")
					if err != nil {
						return err
					}
					return runLocalesInit(dir, tag, c.Bool("force"), out.stdout)
				},
			},
			{
				Name:      "sync",
				Usage:     "add missing keys from locales/en.json into locales/<tag>.json",
				ArgsUsage: "<tag> [dir]",
				Action: func(c *cli.Context) error {
					tag, dir, err := localeArgs(c, "sync")
					if err != nil {
						return err
					}
					return runLocalesSync(dir, tag, out.stdout)
				},
			},
		},
	}
}

// localeArgs returns the tag and the project's directory that name, a
// subcommand of locales, takes.
func localeArgs(c *cli.Context, name string) (tag, dir string, err error) {
	if c.NArg() < 1 {
		return "", "", errors.Errorf("usage: modlock locales %s <tag> [dir]", name)
	}
	return c.Args().Get(0), cmp.Or(c.Args().Get(1), "."), nil
}

// runLocalesCheck compares the catalogs of the project in dir with English and
// writes what it found to out. A mismatched placeholder is an error, and with
// strict so is a missing key.
func runLocalesCheck(dir string, strict bool, out io.Writer) error {
	// Read the catalogs.
	catalogs, err := check.LoadLocales(os.DirFS(dir))
	if err != nil {
		return err
	}
	if len(catalogs) == 0 {
		fmt.Fprintln(out, "no locales/ directory found (optional)")
		return nil
	}

	// Say how much of the English catalog each one has.
	base := catalogs["en"]
	for _, tag := range slices.Sorted(maps.Keys(catalogs)) {
		catalog := catalogs[tag]
		switch {
		case tag == "en":
			fmt.Fprintf(out, "en: %d keys (source)\n", len(catalog))
		case base == nil:
			fmt.Fprintf(out, "%s: %d keys\n", tag, len(catalog))
		default:
			matched := 0
			for key := range base {
				if _, ok := catalog[key]; ok {
					matched++
				}
			}
			fmt.Fprintf(out, "%s: %d/%d keys\n", tag, matched, len(base))
		}
	}

	// Name each difference.
	var mismatched, missing int
	for _, f := range check.CompareLocales(catalogs) {
		at := check.LocalesDir + "/" + f.Locale + ".json: " + f.Key
		switch f.Kind {
		case check.LocaleFindingPlaceholderMismatch:
			mismatched++
			fmt.Fprintf(out, "error: %s: placeholder mismatch (%s)\n", at, f.Detail)
		case check.LocaleFindingMissing:
			missing++
			fmt.Fprintln(out, "missing: "+at)
		case check.LocaleFindingExtra:
			fmt.Fprintln(out, "extra: "+at)
		}
	}
	if mismatched > 0 {
		return errors.Errorf("%d placeholder mismatch(es) found", mismatched)
	}
	if strict && missing > 0 {
		return errors.Errorf("%d missing translation key(s) found", missing)
	}
	return nil
}

// loadBaseLocale normalizes rawTag and reads the base locales/en.json catalog
// alongside the target locale file path.
func loadBaseLocale(dir, rawTag string) (tag, targetPath string, base map[string]string, err error) {
	// Normalize the requested locale tag before reading the base catalog.
	tag = check.NormalizeLocale(rawTag)
	if tag == "" {
		return "", "", nil, errors.Errorf("invalid locale tag %q", rawTag)
	}
	baseData, err := os.ReadFile(filepath.Join(dir, check.LocalesDir, "en.json"))
	if err != nil {
		return "", "", nil, errors.Wrap(err, "read locales/en.json")
	}
	base, err = check.ParseLocaleCatalog(baseData)
	if err != nil {
		return "", "", nil, errors.Wrap(err, "locales/en.json")
	}
	return tag, filepath.Join(dir, check.LocalesDir, tag+".json"), base, nil
}

// runLocalesInit writes the catalog of rawTag from the English one. force
// replaces a catalog that exists.
func runLocalesInit(dir, rawTag string, force bool, out io.Writer) error {
	// Keep a catalog that exists, unless forced.
	tag, targetPath, base, err := loadBaseLocale(dir, rawTag)
	if err != nil {
		return err
	}
	if !force {
		if _, err := os.Stat(targetPath); err == nil {
			return errors.Errorf("%s already exists (use --force to overwrite or `modlock locales sync %s` to add missing keys)", targetPath, tag)
		}
	}

	// Write it.
	if err := writeSortedCatalog(targetPath, base); err != nil {
		return err
	}
	fmt.Fprintf(out, "wrote %s (%d keys)\n", targetPath, len(base))
	return nil
}

// runLocalesSync adds the English entries that the catalog of rawTag lacks.
func runLocalesSync(dir, rawTag string, out io.Writer) error {
	// Read both catalogs.
	_, targetPath, base, err := loadBaseLocale(dir, rawTag)
	if err != nil {
		return err
	}
	targetData, err := os.ReadFile(targetPath)
	if err != nil {
		return errors.Wrapf(err, "read %s", targetPath)
	}
	target, err := check.ParseLocaleCatalog(targetData)
	if err != nil {
		return errors.Wrapf(err, "%s", targetPath)
	}

	// Add what is missing.
	added := 0
	for key, val := range base {
		if _, ok := target[key]; !ok {
			target[key] = val
			added++
		}
	}
	if err := writeSortedCatalog(targetPath, target); err != nil {
		return err
	}
	fmt.Fprintf(out, "synced %s (%d added, %d total)\n", targetPath, added, len(target))
	return nil
}

// writeSortedCatalog writes entries as pretty-printed UTF-8 JSON with sorted keys
// and unescaped HTML characters.
func writeSortedCatalog(filePath string, entries map[string]string) error {
	// Encode them.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(entries); err != nil {
		return errors.Wrap(err, "encode locale catalog")
	}

	// Write the file.
	return os.WriteFile(filePath, buf.Bytes(), 0o644)
}
