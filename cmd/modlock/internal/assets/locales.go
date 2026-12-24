package assets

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

// LocalesCommand checks, scaffolds and syncs optional locales/*.json catalogs.
func LocalesCommand() *cli.Command {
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
					return checkLocales(projectDir(c, 0), c.Bool("strict"), os.Stdout)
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
					if c.NArg() < 1 {
						return errors.New("usage: modlock locales init <tag> [dir]")
					}
					return initLocale(projectDir(c, 1), c.Args().First(), c.Bool("force"), os.Stdout)
				},
			},
			{
				Name:      "sync",
				Usage:     "add missing keys from locales/en.json into locales/<tag>.json",
				ArgsUsage: "<tag> [dir]",
				Action: func(c *cli.Context) error {
					if c.NArg() < 1 {
						return errors.New("usage: modlock locales sync <tag> [dir]")
					}
					return syncLocale(projectDir(c, 1), c.Args().First(), os.Stdout)
				},
			},
		},
	}
}

// projectDir returns the project directory in argument i, or the current one.
func projectDir(c *cli.Context, i int) string {
	return cmp.Or(c.Args().Get(i), ".")
}

// checkLocales prints how complete each catalog of the project at dir is and
// what is wrong with it. It fails on a mismatched placeholder, and when strict
// on a missing key.
func checkLocales(dir string, strict bool, out io.Writer) error {
	// Read the catalogs, which a project may leave out.
	catalogs, err := check.LoadLocales(os.DirFS(dir))
	if err != nil {
		return err
	}
	if len(catalogs) == 0 {
		_, _ = fmt.Fprintln(out, "no locales/ directory found (optional)")
		return nil
	}

	// Count the source's keys that each catalog has.
	base := catalogs["en"]
	for _, tag := range slices.Sorted(maps.Keys(catalogs)) {
		switch {
		case tag == "en":
			_, _ = fmt.Fprintf(out, "en: %d keys (source)\n", len(base))
		case base == nil:
			_, _ = fmt.Fprintf(out, "%s: %d keys\n", tag, len(catalogs[tag]))
		default:
			matched := 0
			for key := range base {
				if _, ok := catalogs[tag][key]; ok {
					matched++
				}
			}
			_, _ = fmt.Fprintf(out, "%s: %d/%d keys\n", tag, matched, len(base))
		}
	}

	// Print each finding.
	var mismatched, missing int
	for _, f := range check.CompareLocales(catalogs) {
		switch f.Kind {
		case check.LocaleFindingPlaceholderMismatch:
			mismatched++
			_, _ = fmt.Fprintf(out, "error: %s/%s.json: %s: placeholder mismatch (%s)\n", check.LocalesDir, f.Locale, f.Key, f.Detail)
		case check.LocaleFindingMissing:
			missing++
			_, _ = fmt.Fprintf(out, "missing: %s/%s.json: %s\n", check.LocalesDir, f.Locale, f.Key)
		case check.LocaleFindingExtra:
			_, _ = fmt.Fprintf(out, "extra: %s/%s.json: %s\n", check.LocalesDir, f.Locale, f.Key)
		}
	}

	// Fail on what breaks a translation.
	switch {
	case mismatched > 0:
		return errors.Errorf("%d placeholder mismatch(es) found", mismatched)
	case strict && missing > 0:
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

	// Read it.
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

// initLocale writes the catalog of rawTag as a copy of the source's, replacing
// one that exists only with force.
func initLocale(dir, rawTag string, force bool, out io.Writer) error {
	// Read the source, and keep a catalog that exists.
	tag, targetPath, base, err := loadBaseLocale(dir, rawTag)
	if err != nil {
		return err
	}
	if !force {
		if _, err := os.Stat(targetPath); err == nil {
			return errors.Errorf("%s already exists (use --force to overwrite or `modlock locales sync %s` to add missing keys)", targetPath, tag)
		}
	}

	// Write the copy.
	if err := writeSortedCatalog(targetPath, base); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "wrote %s (%d keys)\n", targetPath, len(base))
	return nil
}

// syncLocale adds the source's keys that the catalog of rawTag lacks to it.
func syncLocale(dir, rawTag string, out io.Writer) error {
	// Read the source and the catalog.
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
	_, _ = fmt.Fprintf(out, "synced %s (%d added, %d total)\n", targetPath, added, len(target))
	return nil
}

// writeSortedCatalog writes entries as pretty-printed UTF-8 JSON with sorted keys
// and unescaped HTML characters.
func writeSortedCatalog(filePath string, entries map[string]string) error {
	// Encode the catalog, whose keys the encoder sorts.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(entries); err != nil {
		return errors.Wrap(err, "encode locale catalog")
	}
	return os.WriteFile(filePath, buf.Bytes(), 0o644)
}
