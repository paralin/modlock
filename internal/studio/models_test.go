package studio

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paralin/modlock/source2/vpk"
)

// openModels returns the assets of a game whose archive holds empty files with
// the given names.
func openModels(t *testing.T, names ...string) *Assets {
	// Write the files.
	t.Helper()
	files, dir := t.TempDir(), t.TempDir()
	for _, name := range names {
		path := filepath.Join(files, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Pack them as the game's archive.
	archive, err := os.Create(filepath.Join(dir, "pak01_dir.vpk"))
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	if err := vpk.Write(archive, os.DirFS(files)); err != nil {
		t.Fatal(err)
	}
	return OpenAssets(dir)
}

// TestReadViews reads each camera, takes a pair when none is given, and
// circles the model for a turntable.
func TestReadViews(t *testing.T) {
	for _, test := range []struct {
		flags []string
		turns int
		want  []renderView
	}{
		{nil, 0, []renderView{{"left", 35, 15}, {"right", -35, 15}}},
		{[]string{"top:0:80.5"}, 0, []renderView{{"top", 0, 80.5}}},
		{nil, 4, []renderView{{"yaw000", 0, 10}, {"yaw090", 90, 10}, {"yaw180", 180, 10}, {"yaw270", 270, 10}}},
		{[]string{"top:0:80"}, 1, []renderView{{"top", 0, 80}, {"yaw000", 0, 10}}},
	} {
		if got, err := renderViews(test.flags, test.turns, 10); err != nil || !slices.Equal(got, test.want) {
			t.Errorf("%q with %d turns gave %v, %v, want %v", test.flags, test.turns, got, err, test.want)
		}
	}
	for _, flag := range []string{"", "top", "top:0", ":0:0", "top:a:0", "top:0:b", "top:0:0:0"} {
		if got, err := renderViews([]string{flag}, 0, 0); err == nil {
			t.Errorf("%q gave %v", flag, got)
		}
	}
}

// TestReadList takes a model from each line, without its comment.
func TestReadList(t *testing.T) {
	file := filepath.Join(t.TempDir(), "models.txt")
	if err := os.WriteFile(file, []byte("# props\n\nlamp=models/lamp.vmdl_c # bright\n  models/box*.vmdl_c\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := []string{"lamp=models/lamp.vmdl_c", "models/box*.vmdl_c"}
	if got, err := readRenderList(file); err != nil || !slices.Equal(got, want) {
		t.Errorf("the list holds %q, %v, want %q", got, err, want)
	}
	if _, err := readRenderList(file + ".missing"); !os.IsNotExist(err) {
		t.Errorf("a missing list gave %v", err)
	}
}

// TestMatchModels names each model a pattern finds after its file, and a named
// one as asked.
func TestMatchModels(t *testing.T) {
	assets := openModels(t, "models/box_a.vmdl_c", "models/box_b.vmdl_c", "models/lamp.vmdl_c")
	want := []renderModel{{"box_a", "models/box_a.vmdl_c"}, {"box_b", "models/box_b.vmdl_c"}, {"light", "models/lamp.vmdl_c"}}
	if got, err := matchModels(assets, []string{"models/box_*.vmdl_c", "light=models/lamp.vmdl_c"}); err != nil || !slices.Equal(got, want) {
		t.Errorf("matched %v, %v, want %v", got, err, want)
	}
	for target, refused := range map[string]string{
		"models/tree.vmdl_c":      "no model in the archive matches",
		"box=models/box_*.vmdl_c": "matches 2 models; a named model must match one",
		"models/[.vmdl_c":         "model ",
	} {
		if got, err := matchModels(assets, []string{target}); err == nil || !strings.Contains(err.Error(), refused) {
			t.Errorf("%q matched %v, %v, want %q", target, got, err, refused)
		}
	}
}
