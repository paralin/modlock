package render

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/paralin/modlock/internal/studio"
	"github.com/paralin/modlock/source2/vpk/vpktest"
)

func TestMapPosesReadsFlagsAndFile(t *testing.T) {
	// Read one pose from a flag and two from a file with comments.
	file := filepath.Join(t.TempDir(), "poses.txt")
	text := "# cameras\nrail 1500 -1500 520 18 135\n\npit 520 0 120 55 0 70 # down\n"
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	poses, err := mapPoses([]string{"tilt:1:2:3:4:5:6:100"}, file)
	if err != nil {
		t.Fatal(err)
	}

	// Each keeps its fields, and a field of view it does not name defaults.
	want := []mapPose{
		{name: "tilt", position: [3]float32{1, 2, 3}, pitch: 4, yaw: 5, roll: 6, fov: 100},
		{name: "rail", position: [3]float32{1500, -1500, 520}, pitch: 18, yaw: 135, fov: 90},
		{name: "pit", position: [3]float32{520, 0, 120}, pitch: 55, fov: 70},
	}
	if len(poses) != len(want) {
		t.Fatalf("got %d poses, want %d", len(poses), len(want))
	}
	for i := range want {
		if poses[i] != want[i] {
			t.Errorf("pose %d is %+v, want %+v", i, poses[i], want[i])
		}
	}
}

func TestMapPosesRefusesBadPoses(t *testing.T) {
	for name, flags := range map[string][]string{
		"none":      nil,
		"short":     {"a:1:2:3:4:5"},
		"text":      {"a:1:2:x:4:5:6"},
		"path":      {"../a:1:2:3:4:5:6"},
		"wide":      {"a:1:2:3:4:5:6:180"},
		"same name": {"a:1:2:3:4:5:6", "a:1:2:3:4:5:7"},
	} {
		if poses, err := mapPoses(flags, ""); err == nil {
			t.Errorf("%s: read %+v, want an error", name, poses)
		}
	}
}

func TestVerticalFovKeepsTheGamesHeight(t *testing.T) {
	// A 4:3 screen at 90 degrees across shows 73.74 degrees up and down.
	if got := verticalFov(90); math.Abs(float64(got)-73.7398) > 0.001 {
		t.Fatalf("got %g", got)
	}
}

func TestFindWorldReadsLooseArchiveOverTheGame(t *testing.T) {
	// Install a game with one map, and pack a loose map beside it.
	game, loose := t.TempDir(), filepath.Join(t.TempDir(), "renamed.vpk")
	pack := func(path string, files map[string][]byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, vpktest.Files(files), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pack(filepath.Join(game, "pak01_dir.vpk"), map[string][]byte{"materials/a.vmat_c": {1}})
	pack(filepath.Join(game, "maps", "dl_a.vpk"), map[string][]byte{"maps/dl_a/world.vwrld_c": {1}})
	pack(loose, map[string][]byte{"maps/my_map/world.vwrld_c": {1}})

	// The loose archive's one map is found whatever the file is called.
	assets := studio.OpenAssets(game, loose)
	name, world, err := findWorld(assets, loose)
	if err != nil || name != "my_map" || world != "maps/my_map/world.vwrld_c" {
		t.Fatalf("loose map is %q at %q, %v", name, world, err)
	}

	// An installed map is found by name, and a missing one is refused.
	if name, _, err := findWorld(assets, "DL_A"); err != nil || name != "dl_a" {
		t.Fatalf("installed map is %q, %v", name, err)
	}
	if _, _, err := findWorld(assets, "dl_b"); err == nil {
		t.Fatal("found a map that is not installed")
	}
}
