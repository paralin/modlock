// Command modlock-pypi packages a Modlock release into per-platform Python
// wheels, each bundling the modlock CLI binary as a console script so
// `pip install modlock` puts `modlock` on PATH:
//
//	modlock-pypi -version v0.2.0 -dist dist -out dist/pypi
//
// -dist contains the release CLI binaries named modlock-<os>-<arch>. Output
// wheels are written to -out. The wheels contain no Python modules; mods import
// the library installed by the CLI.
package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// system describes a target platform for the CLI release binary.
type system struct {
	// release is the binary filename in the release archive.
	release string
	// script is its name once installed.
	script string
	// platform is the wheel's platform tag.
	platform string
}

// systems are the systems the release workflow builds. The command lines link
// no C library, so one Linux wheel serves both glibc and musl.
var systems = []system{
	{"modlock-darwin-arm64", "modlock", "macosx_11_0_arm64"},
	{"modlock-darwin-amd64", "modlock", "macosx_10_12_x86_64"},
	{"modlock-linux-amd64", "modlock", "manylinux_2_17_x86_64.manylinux2014_x86_64.musllinux_1_1_x86_64"},
	{"modlock-linux-arm64", "modlock", "manylinux_2_17_aarch64.manylinux2014_aarch64.musllinux_1_1_aarch64"},
	{"modlock-windows-amd64.exe", "modlock.exe", "win_amd64"},
}

// summary is the package's page on the index, in Markdown.
const summary = `# modlock

Build, test and publish mods for Deadlock. This package installs the
` + "`modlock`" + ` command line:

` + "```sh" + `
pip install modlock
modlock new
` + "```" + `

See https://github.com/paralin/modlock for the guide.
`

// metadataRest is the package's metadata after its version, up to the summary.
const metadataRest = `
Summary: Build, test and publish mods for Deadlock.
Home-page: https://github.com/paralin/modlock
License: MIT
Project-URL: Source, https://github.com/paralin/modlock
Requires-Python: >=3.8
Description-Content-Type: text/markdown

`

func main() {
	// Read the release and the directories from the command line.
	tag := flag.String("version", "", "release tag, such as v0.2.0")
	dist := flag.String("dist", "dist", "directory holding the release's command lines")
	out := flag.String("out", filepath.Join("dist", "pypi"), "directory to write the wheels into")
	flag.Parse()
	version, ok := strings.CutPrefix(*tag, "v")
	if !ok {
		fmt.Fprintln(os.Stderr, "modlock-pypi: -version names a release tag, such as v0.2.0")
		os.Exit(2)
	}

	// Write a wheel per system.
	err := os.MkdirAll(*out, 0o755)
	for _, s := range systems {
		if err == nil {
			err = writeWheel(version, *dist, *out, s)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "modlock-pypi:", err)
		os.Exit(1)
	}
}

// writeWheel writes the wheel of the release at version for s to out, with
// the command line from dist.
func writeWheel(version, dist, out string, s system) error {
	// Read the command line and the license.
	binary, err := os.ReadFile(filepath.Join(dist, s.release))
	if err != nil {
		return err
	}
	license, err := os.ReadFile("LICENSE")
	if err != nil {
		return err
	}

	// Describe the package and the wheel.
	info := "modlock-" + version + ".dist-info/"
	metadata := "Metadata-Version: 2.1\nName: modlock\nVersion: " + version + metadataRest + summary
	wheel := "Wheel-Version: 1.0\nGenerator: modlock-pypi\nRoot-Is-Purelib: false\n"
	for platform := range strings.SplitSeq(s.platform, ".") {
		wheel += "Tag: py3-none-" + platform + "\n"
	}

	// add writes one file to the wheel. The installer copies a script to the
	// PATH and keeps its executable bit.
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	add := func(name string, data []byte, mode os.FileMode) error {
		// Name the file, with its mode when it has one.
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		if mode != 0 {
			header.SetMode(mode)
		}

		// Compress its bytes.
		entry, err := writer.CreateHeader(header)
		if err != nil {
			return err
		}
		_, err = entry.Write(data)
		return err
	}

	// Write each file, and note it with its digest for the record.
	var record strings.Builder
	for _, file := range []struct {
		name string
		data []byte
		mode os.FileMode
	}{
		{"modlock-" + version + ".data/scripts/" + s.script, binary, 0o755},
		{info + "METADATA", []byte(metadata), 0o644},
		{info + "WHEEL", []byte(wheel), 0o644},
		{info + "licenses/LICENSE", license, 0o644},
	} {
		if err := add(file.name, file.data, file.mode); err != nil {
			return err
		}
		digest := sha256.Sum256(file.data)
		fmt.Fprintf(&record, "%s,sha256=%s,%d\n", file.name, base64.RawURLEncoding.EncodeToString(digest[:]), len(file.data))
	}

	// Write the record, which lists itself without a digest, and the wheel.
	record.WriteString(info + "RECORD,,\n")
	if err := add(info+"RECORD", []byte(record.String()), 0); err != nil {
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, "modlock-"+version+"-py3-none-"+s.platform+".whl"), archive.Bytes(), 0o644)
}
