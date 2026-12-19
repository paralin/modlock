package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/check"
	"github.com/pkg/errors"
)

// localesCommand returns the `modlock locales` tool command for checking,
// scaffolding, and syncing optional locales/*.json catalogs.
func localesCommand() *cli.Command {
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
					return runLocalesCheck(dir, c.Bool("strict"), os.Stdout)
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
					tag := c.Args().Get(0)
					dir := "."
					if c.NArg() > 1 {
						dir = c.Args().Get(1)
					}
					return runLocalesInit(dir, tag, c.Bool("force"), os.Stdout)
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
					tag := c.Args().Get(0)
					dir := "."
					if c.NArg() > 1 {
						dir = c.Args().Get(1)
					}
					return runLocalesSync(dir, tag, os.Stdout)
				},
			},
		},
	}
}

func runLocalesCheck(dir string, strict bool, out *os.File) error {
	catalogs, err := check.LoadLocales(os.DirFS(dir))
	if err != nil {
		return err
	}
	if len(catalogs) == 0 {
		_, _ = fmt.Fprintln(out, "no locales/ directory found (optional)")
		return nil
	}

	tags := make([]string, 0, len(catalogs))
	for tag := range catalogs {
		tags = append(tags, tag)
	}
	sort.Strings(tags)

	base := catalogs["en"]
	for _, tag := range tags {
		if tag == "en" {
			_, _ = fmt.Fprintf(out, "en: %d keys (source)\n", len(catalogs[tag]))
			continue
		}
		if base != nil {
			matched := 0
			for key := range base {
				if _, ok := catalogs[tag][key]; ok {
					matched++
				}
			}
			_, _ = fmt.Fprintf(out, "%s: %d/%d keys\n", tag, matched, len(base))
		} else {
			_, _ = fmt.Fprintf(out, "%s: %d keys\n", tag, len(catalogs[tag]))
		}
	}

	findings := check.CompareLocales(catalogs)
	var mismatchCount, missingCount int
	for _, f := range findings {
		switch f.Kind {
		case check.LocaleFindingPlaceholderMismatch:
			mismatchCount++
			_, _ = fmt.Fprintf(out, "error: %s/%s.json: %s: placeholder mismatch (%s)\n", check.LocalesDir, f.Locale, f.Key, f.Detail)
		case check.LocaleFindingMissing:
			missingCount++
			_, _ = fmt.Fprintf(out, "missing: %s/%s.json: %s\n", check.LocalesDir, f.Locale, f.Key)
		case check.LocaleFindingExtra:
			_, _ = fmt.Fprintf(out, "extra: %s/%s.json: %s\n", check.LocalesDir, f.Locale, f.Key)
		}
	}
	if mismatchCount > 0 {
		return errors.Errorf("%d placeholder mismatch(es) found", mismatchCount)
	}
	if strict && missingCount > 0 {
		return errors.Errorf("%d missing translation key(s) found", missingCount)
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

func runLocalesInit(dir, rawTag string, force bool, out *os.File) error {
	tag, targetPath, base, err := loadBaseLocale(dir, rawTag)
	if err != nil {
		return err
	}
	if !force {
		if _, err := os.Stat(targetPath); err == nil {
			return errors.Errorf("%s already exists (use --force to overwrite or `modlock locales sync %s` to add missing keys)", targetPath, tag)
		}
	}
	if err := writeSortedCatalog(targetPath, base); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "wrote %s (%d keys)\n", targetPath, len(base))
	return nil
}

func runLocalesSync(dir, rawTag string, out *os.File) error {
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
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(entries); err != nil {
		return errors.Wrap(err, "encode locale catalog")
	}
	return os.WriteFile(filePath, buf.Bytes(), 0o644)
}
