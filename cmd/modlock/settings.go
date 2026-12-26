package main

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/aperturerobotics/cli"
	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/internal/dist"
	"github.com/paralin/modlock/internal/fsutil"
	"github.com/paralin/modlock/internal/report"
	"github.com/pkg/errors"
)

// setting is a CLI configuration entry exposed by `modlock config`.
type setting struct {
	// name is the setting's name on the command line.
	name string
	// usage says what the setting does and which values it takes.
	usage string
	// get returns the setting's value in config.
	get func(config *modcli.Config) string
	// set changes the setting in config to value.
	set func(config *modcli.Config, value string) error
}

// settings are the entries modlock config lists and changes.
var settings = []setting{{
	name:  "update-check",
	usage: "on to say when a newer modlock is out, off to stop looking",
	get: func(config *modcli.Config) string {
		return onOff(!config.GetSkipUpdateCheck())
	},
	set: func(config *modcli.Config, value string) error {
		on, err := parseOnOff(value)
		config.SkipUpdateCheck = !on
		return err
	},
}, {
	name:  "editor-offer",
	usage: "on to offer the editor extension once, off to never ask",
	get: func(config *modcli.Config) string {
		return onOff(!config.GetEditorOffered())
	},
	set: func(config *modcli.Config, value string) error {
		on, err := parseOnOff(value)
		config.EditorOffered = !on
		return err
	},
}, {
	name:  "channel",
	usage: "stable to update to releases, master to follow the master branch's newest build",
	get: func(config *modcli.Config) string {
		return string(updateChannel(config))
	},
	set: func(config *modcli.Config, value string) error {
		channel, err := dist.ParseChannel(value)
		config.Channel = string(channel)
		return err
	},
}}

// configCommand lists and updates CLI settings.
func configCommand(out *printer) *cli.Command {
	return &cli.Command{
		Name:  "config",
		Usage: "list the command line's settings, or change one with set",
		Action: func(c *cli.Context) error {
			// Read the settings.
			config, path, err := readConfig()
			if err != nil {
				return err
			}

			// Print each setting and its value, followed by the config file path,
			// in aligned columns.
			width := len("file")
			for _, entry := range settings {
				width = max(width, len(entry.name))
			}
			for _, entry := range settings {
				out.Print(report.Field(fmt.Sprintf("%-*s", width, entry.name), fmt.Sprintf("%-6s %s", entry.get(config), paint(out.color, dim, entry.usage))))
			}
			out.Print(report.Field(fmt.Sprintf("%-*s", width, "file"), path))
			return nil
		},
		Subcommands: []*cli.Command{{
			Name:      "set",
			Usage:     "change a setting, such as: modlock config set update-check off",
			ArgsUsage: "NAME VALUE",
			Action: func(c *cli.Context) error {
				// Find the setting.
				if c.NArg() != 2 {
					return errors.New("name a setting and its value, such as: modlock config set update-check off")
				}
				at := slices.IndexFunc(settings, func(entry setting) bool { return entry.name == c.Args().Get(0) })
				if at < 0 {
					return errors.Errorf("modlock has no setting %q; modlock config lists them", c.Args().Get(0))
				}
				entry := settings[at]

				// Change it and save the file.
				config, path, err := readConfig()
				if err != nil {
					return err
				}
				if err := entry.set(config, c.Args().Get(1)); err != nil {
					return errors.Wrap(err, entry.name)
				}
				if err := writeConfig(path, config); err != nil {
					return err
				}
				out.Print(report.Text(entry.name + " is " + entry.get(config)))
				return nil
			},
		}},
	}
}

// configFile returns the CLI config file path.
func configFile() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", errors.Wrap(err, "find the configuration directory")
	}
	return filepath.Join(dir, "modlock", "config.json"), nil
}

// readConfig loads the CLI config and its file path, returning defaults if the
// file does not exist.
func readConfig() (*modcli.Config, string, error) {
	// Find and read the file.
	path, err := configFile()
	if err != nil {
		return nil, "", err
	}
	config := &modcli.Config{}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return config, path, nil
	}
	if err != nil {
		return nil, "", errors.Wrap(err, "read the settings")
	}

	// Decode it.
	if err := config.UnmarshalJSON(data); err != nil {
		return nil, "", errors.Wrapf(err, "%s is not valid; correct or delete it", path)
	}
	return config, path, nil
}

// writeConfig saves config to path whole: a failed write leaves the old file.
func writeConfig(path string, config *modcli.Config) error {
	// Encode the settings.
	data, err := config.MarshalJSON()
	if err != nil {
		return errors.Wrap(err, "save the settings")
	}

	// Write them.
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return errors.Wrap(err, "save the settings")
	}
	return errors.Wrap(fsutil.WriteFile(path, append(data, '\n'), 0o644), "save the settings")
}

// onOff names a switch's state.
func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// parseOnOff reads a switch's state from value, such as on, off, true or 0.
func parseOnOff(value string) (bool, error) {
	switch strings.ToLower(value) {
	case "on", "true", "yes", "1":
		return true, nil
	case "off", "false", "no", "0":
		return false, nil
	}
	return false, errors.Errorf("%q is neither on nor off", value)
}

// updateCommand installs a newer build of the command line over itself: the
// newest release, or the newest build of the master branch on that channel.
func updateCommand(out *printer) *cli.Command {
	return &cli.Command{
		Name:    "update",
		Aliases: []string{"upgrade"},
		Usage:   "install the newest modlock over this one, from the releases or the master branch",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "check", Usage: "only say whether a newer build is out"},
			&cli.StringFlag{Name: "release", Usage: "install this release, such as v0.1.9, even an older one"},
			&cli.StringFlag{Name: "channel", Usage: "follow stable, the releases, or master, the newest commit's build, from now on"},
			&cli.BoolFlag{Name: "from-source", Usage: "build the master branch on this computer instead of downloading a build"},
		},
		Action: func(c *cli.Context) error {
			// Follow the channel asked for from now on, else the one kept.
			config, path, err := readConfig()
			if err != nil {
				return err
			}
			channel := updateChannel(config)
			if name := c.String("channel"); name != "" {
				if channel, err = dist.ParseChannel(name); err != nil {
					return errors.Wrap(err, "--channel")
				}
			}
			if !c.Bool("check") && string(channel) != string(updateChannel(config)) {
				config.Channel = string(channel)
				if err := writeConfig(path, config); err != nil {
					return err
				}
				out.Print(report.Text("modlock update follows " + string(channel) + " from now on"))
			}

			// A source build finds the newest commit itself.
			if c.Bool("from-source") {
				return updateFromSource(c.Context, out)
			}

			// Choose the build: the release asked for, or the channel's newest.
			target := c.String("release")
			if target == "" {
				latest, err := channel.Latest(c.Context)
				if err != nil {
					return err
				}
				channel.Remember(latest)
				target = latest
			}
			if !dist.Published(target) {
				return errors.Errorf("--release names %q, which is not a release tag such as v0.1.9", target)
			}

			// Stop when this is already the build, or only a check was asked.
			if target == Version {
				out.Print(report.Note(report.Good, "modlock "+Version+" is the newest "+buildOf(channel)))
				return nil
			}
			if c.Bool("check") && out.json {
				out.update(target)
				return nil
			}
			if c.Bool("check") {
				out.Print(report.Note(report.Warn, "modlock "+target+" is out, and this is "+Version+"; run modlock update to install it"))
				return nil
			}

			// Replace this executable with the build's. A push to master can
			// replace its build during the download, so follow it once.
			exe, err := updatable(target)
			if err != nil {
				return err
			}
			out.Print(report.Note(report.Wait, "downloading modlock "+target+" for "+runtime.GOOS+" "+runtime.GOARCH))
			err = dist.Update(c.Context, target, exe)
			if errors.Is(err, dist.ErrSuperseded) {
				if target, err = channel.Latest(c.Context); err != nil {
					return err
				}
				err = dist.Update(c.Context, target, exe)
			}
			if err != nil {
				return explainInstall(err, exe)
			}
			out.Print(report.Note(report.Good, "updated "+exe+" from "+Version+" to "+target))
			return nil
		},
	}
}

// updateChannel returns the channel the settings follow, which is stable
// unless they name another. A name no longer known also means stable.
func updateChannel(config *modcli.Config) dist.Channel {
	channel, err := dist.ParseChannel(config.GetChannel())
	if err != nil {
		return dist.StableChannel
	}
	return channel
}

// buildOf names what a channel's versions are.
func buildOf(channel dist.Channel) string {
	if channel == dist.MasterChannel {
		return "build of master"
	}
	return "release"
}

// updatable returns the executable an update to target replaces, or how to
// update a command line that a package manager installed.
func updatable(target string) (string, error) {
	// Leave an install that npm owns to npm.
	exe, err := dist.Executable()
	if err != nil {
		return "", err
	}
	if strings.Contains(filepath.ToSlash(exe), "/node_modules/@modlock/") {
		if !dist.Released(target) {
			return "", errors.Errorf("npm installed %s, and npm carries only releases; install modlock from its release page to follow master", exe)
		}
		return "", errors.Errorf("npm installed %s; run npm install @modlock/modlock@%s to update it", exe, strings.TrimPrefix(target, "v"))
	}
	return exe, nil
}

// updateFromSource builds the master branch on this computer and installs
// the result over this command line.
func updateFromSource(ctx context.Context, out *printer) error {
	// Find the executable to replace.
	exe, err := updatable(string(dist.MasterChannel))
	if err != nil {
		return err
	}

	// Build over it, showing the tools' output.
	out.Print(report.Note(report.Wait, "building modlock from the master branch; the first build compiles the game server, which takes several minutes"))
	version, err := dist.BuildSource(ctx, exe, os.Stderr)
	if err != nil {
		return explainInstall(err, exe)
	}
	out.Print(report.Note(report.Good, "updated "+exe+" from "+Version+" to "+version+", built from source"))
	return nil
}

// explainInstall names the next step for an update that could not replace
// exe.
func explainInstall(err error, exe string) error {
	if !errors.Is(err, fs.ErrPermission) {
		return err
	}
	if runtime.GOOS == "windows" {
		return errors.Wrapf(err, "modlock cannot replace %s; run modlock update from a terminal opened as administrator", exe)
	}
	return errors.Wrapf(err, "modlock cannot replace %s; run sudo modlock update", exe)
}

// checkForUpdate looks for a newer build on the settings' channel in the
// background and tells out, unless this is a development build, the command
// reports releases itself or runs in the background, or the settings,
// MODLOCK_NO_UPDATE_CHECK or CI turn the check off.
func checkForUpdate(ctx context.Context, out *printer, command string) {
	// Skip the check where it is off, would repeat the command, or runs in
	// the background.
	if command == "update" || command == "upgrade" || command == "config" || command == "daemon" || command == "mcp" {
		return
	}
	if os.Getenv("MODLOCK_NO_UPDATE_CHECK") != "" || os.Getenv("CI") != "" {
		return
	}
	config, _, err := readConfig()
	if err != nil || config.GetSkipUpdateCheck() {
		return
	}

	// Look, from the cache at once and from GitHub at most daily.
	updateChannel(config).Check(ctx, Version, out.update)
}
