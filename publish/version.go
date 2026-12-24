package publish

import (
	"strconv"
	"strings"

	"github.com/pkg/errors"
	"golang.org/x/mod/semver"
)

// playtestLabel starts the prerelease part of a playtest version.
const playtestLabel = "-play."

// NextPlaytestVersion returns the version of the next playtest build, such as
// 1.2.4-play.3, which is above every published version. current is the
// version in the project's mod.json. A current version above every published
// one is the release being worked on, so its playtests come just before it.
// Otherwise they come just before the next patch.
// Versions that are not semantic versions do not count.
func NextPlaytestVersion(current string, published []string) (string, error) {
	// Find the highest published version, and each release's last playtest.
	highest := ""
	builds := make(map[string]uint64)
	for _, version := range published {
		version = canonical(version)
		if semver.Compare(version, highest) > 0 {
			highest = version
		}
		if core, build, ok := cutPlaytest(version); ok {
			builds[core] = max(builds[core], build)
		}
	}
	patch, err := nextPatch(highest)
	if err != nil {
		return "", err
	}

	// Playtest the release in mod.json, the one the highest version leads to,
	// or the next patch, whichever first lands above the highest version.
	for _, core := range []string{coreOf(canonical(current)), coreOf(highest), patch} {
		next := core + playtestLabel + strconv.FormatUint(builds[core]+1, 10)
		if semver.Compare(next, highest) > 0 {
			return strings.TrimPrefix(next, "v"), nil
		}
	}
	return "", errors.Errorf("no playtest version is above %s", highest)
}

// canonical returns version as semver takes it, such as v1.2.0 for 1.2, or
// empty when it is not a semantic version.
func canonical(version string) string {
	return semver.Canonical("v" + version)
}

// cutPlaytest splits a playtest version such as v1.2.4-play.3 into the
// release it leads to and its build, and reports whether version is one.
func cutPlaytest(version string) (core string, build uint64, ok bool) {
	core, number, ok := strings.Cut(version, playtestLabel)
	if !ok {
		return "", 0, false
	}
	build, err := strconv.ParseUint(number, 10, 64)
	return core, build, err == nil
}

// coreOf returns version without its prerelease part.
func coreOf(version string) string {
	core, _, _ := strings.Cut(version, "-")
	return core
}

// nextPatch returns the release one patch after version, or v0.0.1 when
// version is empty.
func nextPatch(version string) (string, error) {
	// A mod with no semantic version yet starts from zero.
	if version == "" {
		version = "v0.0.0"
	}
	core := coreOf(version)
	minor := semver.MajorMinor(core)
	patch, err := strconv.ParseUint(strings.TrimPrefix(core, minor+"."), 10, 63)
	if err != nil {
		return "", errors.Wrap(err, "count past version "+version)
	}
	return minor + "." + strconv.FormatUint(patch+1, 10), nil
}
