package render

import (
	"bufio"
	"context"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/internal/studio"
	"github.com/pkg/errors"
)

// defaultMapFov is the field of view of a pose that names none, the game's
// own default.
const defaultMapFov = 90

// maxPictureSide is the longest side a map's picture may have, which every
// GPU that runs the game can draw.
const maxPictureSide = 8192

// listMap opens the game's assets, with a loose map's archive over them, and
// lists a shot of the map from each pose.
func listMap(ctx context.Context, out *output.Printer, options Options) (*job, error) {
	// Refuse to draw both.
	if len(options.Models) != 0 {
		return nil, errors.New("name either models or a --map, not both")
	}

	// Read the poses and the pictures' size.
	poses, err := mapPoses(options.Poses, options.PosesFile)
	if err != nil {
		return nil, err
	}
	width, height := options.Width, options.Height
	if min(width, height) < 1 || max(width, height) > maxPictureSide {
		return nil, errors.Errorf("a picture's sides must be from 1 to %d pixels", maxPictureSide)
	}

	// Open the archives and find the map's world.
	work, err := openJob(ctx, out, mapArchives(options.Map)...)
	if err != nil {
		return nil, err
	}
	name, world, err := findWorld(work.assets, options.Map)
	if err != nil {
		return nil, err
	}

	// List a shot of the world at each pose.
	for _, pose := range poses {
		work.add(&studio.Shot{Subject: &studio.Shot_Map{Map: &studio.MapShot{
			World:    world,
			Position: pose.position[:],
			Pitch:    pose.pitch,
			Yaw:      pose.yaw,
			Roll:     pose.roll,
			Fov:      verticalFov(pose.fov),
			Width:    uint32(width),
			Height:   uint32(height),
			Exposure: float32(options.Exposure),
		}}}, Picture{filepath.Join(options.Dir, pose.name+".png"), name + " " + pose.name})
	}
	return work, nil
}

// mapPose is one named camera in a map: a position in units and Source
// angles in degrees, with the field of view as the game counts it.
type mapPose struct {
	name             string
	position         [3]float32
	pitch, yaw, roll float32
	fov              float64
}

// verticalFov converts the game's field of view, the horizontal angle a 4:3
// screen shows, to the vertical angle every screen shows.
func verticalFov(fov float64) float32 {
	return float32(2 * math.Atan(math.Tan(fov*math.Pi/360)*3/4) * 180 / math.Pi)
}

// parsePose reads a pose's fields: a name, then the three coordinates, pitch
// and yaw, then roll when rolls is set, then an optional field of view.
func parsePose(fields []string, rolls bool) (mapPose, error) {
	// Check the count before reading any number.
	least := 6
	if rolls {
		least = 7
	}
	if len(fields) < least || len(fields) > least+1 || fields[0] == "" {
		return mapPose{}, errors.Errorf("want %d or %d fields, got %d", least, least+1, len(fields))
	}
	if strings.ContainsAny(fields[0], `/\`) {
		return mapPose{}, errors.Errorf("name %q holds a slash", fields[0])
	}

	// Read the numbers.
	values := make([]float64, len(fields)-1)
	for i, field := range fields[1:] {
		v, err := strconv.ParseFloat(field, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return mapPose{}, errors.Errorf("%q is not a number", field)
		}
		values[i] = v
	}

	// Place the camera, and take what is left as roll and field of view.
	pose := mapPose{
		name:     fields[0],
		position: [3]float32{float32(values[0]), float32(values[1]), float32(values[2])},
		pitch:    float32(values[3]),
		yaw:      float32(values[4]),
		fov:      defaultMapFov,
	}
	rest := values[5:]
	if rolls {
		pose.roll, rest = float32(rest[0]), rest[1:]
	}
	if len(rest) != 0 {
		pose.fov = rest[0]
	}
	if pose.fov <= 0 || pose.fov >= 180 {
		return mapPose{}, errors.Errorf("field of view %g is not between 0 and 180", pose.fov)
	}
	return pose, nil
}

// mapPoses reads the poses of the --pose flags and then of the file, one per
// line with # starting a comment. Every name must be used once, since it
// names a picture.
func mapPoses(flags []string, file string) ([]mapPose, error) {
	// Read the flags.
	var poses []mapPose
	for _, flag := range flags {
		pose, err := parsePose(strings.Split(flag, ":"), true)
		if err != nil {
			return nil, errors.Wrapf(err, "pose %q", flag)
		}
		poses = append(poses, pose)
	}

	// Read the file's lines.
	if file != "" {
		f, err := os.Open(file)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		scanner := bufio.NewScanner(f)
		for line := 1; scanner.Scan(); line++ {
			text, _, _ := strings.Cut(scanner.Text(), "#")
			fields := strings.Fields(text)
			if len(fields) == 0 {
				continue
			}
			pose, err := parsePose(fields, false)
			if err != nil {
				return nil, errors.Wrapf(err, "%s:%d", file, line)
			}
			poses = append(poses, pose)
		}
		if err := scanner.Err(); err != nil {
			return nil, err
		}
	}

	// Refuse two pictures with one name.
	if len(poses) == 0 {
		return nil, errors.New("give at least one camera with --pose or --poses")
	}
	seen := map[string]bool{}
	for _, pose := range poses {
		if seen[pose.name] {
			return nil, errors.Errorf("two poses are named %q", pose.name)
		}
		seen[pose.name] = true
	}
	return poses, nil
}

// mapArchives returns the archives to read over the game's for the map given:
// the archive itself for a path to one, or none for a map's name.
func mapArchives(name string) []string {
	if strings.HasSuffix(strings.ToLower(name), ".vpk") {
		return []string{name}
	}
	return nil
}

// findWorld returns the map's name and the archive path of its world: the one
// world of an archive given by its path, or the world of the installed map of
// that name.
func findWorld(assets *studio.Assets, given string) (string, string, error) {
	// Look in the loose archive, or under the installed map's directory.
	name := strings.ToLower(given)
	var worlds []string
	if archives := mapArchives(given); archives != nil {
		found, err := studio.Worlds(archives[0])
		if err != nil {
			return "", "", err
		}
		worlds = found
		name = strings.TrimSuffix(filepath.Base(name), ".vpk")
	} else {
		found, err := assets.Match("maps/" + name + "/world.vwrld_c")
		if err != nil {
			return "", "", err
		}
		worlds = found
	}

	// The map must have one world, whose directory names it.
	if len(worlds) == 0 {
		return "", "", errors.Errorf("%s holds no compiled map; name an installed map, such as dl_midtown, or the path of a map's .vpk", given)
	}
	for _, world := range worlds {
		if world == "maps/"+name+"/world.vwrld_c" {
			return name, world, nil
		}
	}
	if len(worlds) > 1 {
		return "", "", errors.Errorf("%s holds %d maps, none named %s", given, len(worlds), name)
	}
	return strings.TrimSuffix(strings.TrimPrefix(worlds[0], "maps/"), "/world.vwrld_c"), worlds[0], nil
}
