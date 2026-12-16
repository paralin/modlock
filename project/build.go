package project

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"time"

	"github.com/paralin/modlock/boards"
	"github.com/paralin/modlock/check"
	"github.com/paralin/modlock/internal/filelock"
	"github.com/paralin/modlock/internal/fileretry"
	"github.com/paralin/modlock/metrics"
	"github.com/paralin/modlock/persist"
	"github.com/paralin/modlock/settings"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// Entry is the built WebAssembly module's file name in a built mod.
const Entry = "mod.wasm"

// Mode chooses what a script mod's build favors.
type Mode int

const (
	// Release is the build publishing makes. A script mod whose mod.json
	// asks for RUNTIME_WASM compiles to WebAssembly with scriptc, which runs
	// it faster, and bundles for QuickJS when scriptc cannot compile it;
	// every other script mod bundles for QuickJS. scriptc takes about a
	// minute and gigabytes of memory, so a mod asks for it only when its
	// frames run too long on QuickJS.
	Release Mode = iota
	// Dev bundles a script mod for QuickJS, which builds in a moment.
	Dev
)

// buildLock is the file in Output that a build holds exclusively, so two
// builds of one project, such as a watch's and an explicit modlock build,
// take turns instead of erasing each other's staged files.
const buildLock = ".build.lock"

// Build checks the project and writes the built mod to Output. Check and
// compiler errors go to output and fail the build with a *CheckError that
// locates them; a failed build leaves the previous built mod in place.
// Builds of one project run one at a time; a second waits for the first.
func (p *Project) Build(ctx context.Context, output io.Writer, mode Mode) error {
	// Wait for any other build of this project to finish.
	if err := os.MkdirAll(p.Output(), 0o755); err != nil {
		return errors.Wrap(err, "create the build directory")
	}
	held, err := filelock.Lock(filepath.Join(p.Output(), buildLock), true, true)
	if err != nil {
		return errors.Wrap(err, "wait for the other build")
	}
	defer held.Close()

	// Check the declarations, and ship the map and client content, before
	// compiling.
	if err := settings.Validate(p.Manifest); err != nil {
		return err
	}
	if err := metrics.Validate(p.Manifest); err != nil {
		return err
	}
	if err := boards.Validate(p.Manifest); err != nil {
		return err
	}
	if err := persist.Validate(p.Manifest); err != nil {
		return err
	}
	if err := p.shipMap(); err != nil {
		return err
	}
	for _, dir := range check.ShippedDirs {
		if err := p.shipDir(dir); err != nil {
			return err
		}
	}
	if err := p.buildContent(); err != nil {
		return err
	}

	// Compile the mod for its language.
	switch p.Manifest.GetLanguage() {
	case wasm.Manifest_LANGUAGE_GO:
		return p.buildGo(ctx, output)
	case wasm.Manifest_LANGUAGE_TYPESCRIPT, wasm.Manifest_LANGUAGE_JAVASCRIPT:
		return p.buildScript(ctx, output, mode)
	case wasm.Manifest_LANGUAGE_LUAU:
		return p.buildLuau(ctx, output)
	case wasm.Manifest_LANGUAGE_PYTHON:
		return p.buildPython(ctx, output)
	default:
		return errors.Errorf("modlock cannot build %s mods yet", p.Manifest.GetLanguage())
	}
}

// buildGo vets the Go project and compiles it to a WebAssembly module.
func (p *Project) buildGo(ctx context.Context, output io.Writer) error {
	// Vet and compile for WASI, in the project directory, locating the
	// problems a failed step reports.
	run := func(source string, arguments ...string) error {
		// Run the step, keeping a copy of its output.
		var printed bytes.Buffer
		cmd := exec.CommandContext(ctx, "go", arguments...)
		cmd.Dir = p.Dir
		cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
		cmd.Stdout = io.MultiWriter(output, &printed)
		cmd.Stderr = cmd.Stdout

		// Locate the problems a failed step reports.
		if err := cmd.Run(); err != nil {
			return &CheckError{
				Err:         errors.Wrap(err, source),
				Diagnostics: goDiagnostics(p.Dir, source, printed.Bytes()),
			}
		}
		return nil
	}

	// Vet, then compile to a staged module.
	if err := run("go vet", "vet", "./..."); err != nil {
		return err
	}
	staged := filepath.Join(p.Output(), Entry+".tmp")
	if err := run("go build", "build", "-buildmode=c-shared", "-o", staged, "."); err != nil {
		_ = os.Remove(staged)
		return err
	}

	// Replace the module, then the manifest that names it.
	if err := fileretry.Rename(staged, filepath.Join(p.Output(), Entry)); err != nil {
		return errors.Wrap(err, "write the module")
	}
	return p.writeBuiltManifest(wasm.Manifest_RUNTIME_WASM, Entry)
}

// shipMap copies the project's map archives into the built mod: every
// maps/hl_<name>.vpk, both the map the mod plays on and any map a Panorama
// scene panel draws, and maps/<map>.bsp, the Quake collision of the map the
// manifest plays. It removes a shipped map file the project no longer has, so
// the build carries exactly the project's maps. It refuses an archive that is
// not a mod's map, which every player's game would refuse to mount.
func (p *Project) shipMap() error {
	// List the files to ship: each archive, and the played map's collision.
	archives, err := filepath.Glob(filepath.Join(p.Dir, check.MapsDir, "*.vpk"))
	if err != nil {
		return errors.Wrap(err, "list the maps")
	}
	names := make([]string, 0, len(archives)+1)
	for _, archive := range archives {
		name := filepath.Base(archive)
		if _, err := check.ContentName(path.Join(check.MapsDir, name)); err != nil {
			return err
		}
		names = append(names, name)
	}
	if played := p.Manifest.GetMap(); played != "" && filepath.IsLocal(played) {
		names = append(names, played+".bsp")
	}

	// Copy each, then remove the map files the project dropped.
	shipped := map[string]bool{}
	for _, name := range names {
		ok, err := p.shipMapFile(name)
		if err != nil {
			return err
		}
		shipped[name] = ok
	}
	built, err := filepath.Glob(filepath.Join(p.Output(), check.MapsDir, "*"))
	if err != nil {
		return errors.Wrap(err, "list the shipped maps")
	}
	for _, file := range built {
		name := filepath.Base(file)
		if ext := filepath.Ext(name); (ext == ".vpk" || ext == ".bsp") && !shipped[name] {
			if err := os.Remove(file); err != nil {
				return errors.Wrap(err, "remove a dropped map")
			}
		}
	}
	return nil
}

// shipDir copies one of the project's shipped directories, such as data/
// with the files the mod reads through readFile, into the built mod's,
// replacing the previous one; a failed copy leaves it in place. A project
// without the directory ships none.
func (p *Project) shipDir(dir string) error {
	// Stage a copy of the project's directory.
	final := filepath.Join(p.Output(), dir)
	staged := final + ".tmp"
	if err := os.RemoveAll(staged); err != nil {
		return errors.Wrap(err, "copy "+dir)
	}
	defer os.RemoveAll(staged)
	source := filepath.Join(p.Dir, dir)
	_, err := os.Stat(source)
	shipped := err == nil
	if shipped {
		if err := os.CopyFS(staged, os.DirFS(source)); err != nil {
			return errors.Wrap(err, "copy "+dir)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return errors.Wrap(err, "read "+dir)
	}

	// Replace the previous copy with it.
	if err := os.RemoveAll(final); err != nil {
		return errors.Wrap(err, "copy "+dir)
	}
	if !shipped {
		return nil
	}
	return errors.Wrap(fileretry.Rename(staged, final), "copy "+dir)
}

// shipMapFile copies one map file, when the project has it, and reports
// whether it did.
func (p *Project) shipMapFile(name string) (bool, error) {
	// Open the project's map file; a stock map has none.
	source, err := os.Open(filepath.Join(p.Dir, check.MapsDir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, errors.Wrap(err, "read the map")
	}
	defer source.Close()

	// Keep a copy with the source's size and time, which an earlier build
	// made, so a build that did not change the map never replaces the archive
	// a running session reads.
	dir := filepath.Join(p.Output(), check.MapsDir)
	from, err := source.Stat()
	if err != nil {
		return false, errors.Wrap(err, "read the map")
	}
	if to, err := os.Stat(filepath.Join(dir, name)); err == nil && to.Size() == from.Size() && to.ModTime().Equal(from.ModTime()) {
		return true, nil
	}

	// Stage the copy so a failed one leaves the previous map in place.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, errors.Wrap(err, "create the maps directory")
	}
	staged, err := os.CreateTemp(dir, name+".*.tmp")
	if err != nil {
		return false, errors.Wrap(err, "copy the map")
	}
	defer os.Remove(staged.Name())
	if _, err := io.Copy(staged, source); err != nil {
		staged.Close()
		return false, errors.Wrap(err, "copy the map")
	}

	// CreateTemp makes the file private; a shipped map is readable like the
	// rest of the build.
	if err := staged.Chmod(0o644); err != nil {
		staged.Close()
		return false, errors.Wrap(err, "copy the map")
	}
	if err := staged.Close(); err != nil {
		return false, errors.Wrap(err, "copy the map")
	}
	if err := os.Chtimes(staged.Name(), time.Time{}, from.ModTime()); err != nil {
		return false, errors.Wrap(err, "copy the map")
	}
	err = fileretry.Rename(staged.Name(), filepath.Join(dir, name))
	return err == nil, errors.Wrap(err, "copy the map")
}
