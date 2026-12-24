package sandbox

import (
	"os"
	"path"
	"path/filepath"
	"strconv"

	"github.com/paralin/modlock/source2/entitylump"
	"github.com/paralin/modlock/source2/vpk"
	"github.com/pkg/errors"
)

// entityFixtureFile is the name of an EntityFixture in a data directory.
const entityFixtureFile = "sandbox-entities.json"

// mapEntities returns the keyvalues of each entity in the session's map. For
// each built mod, and then for the project beside its services, it tries the
// map archive maps/<map>.vpk and then the fixture data/sandbox-entities.json.
// It takes the first source that reads whole and holds an entity, so a source
// that fails partway adds nothing, and logs a source that exists but fails.
func mapEntities(config Config, log func(text string)) []map[string]any {
	// List the directories, nearest the mod first.
	if config.Map == "" {
		return nil
	}
	var dirs []string
	for _, mod := range config.Mods {
		dirs = append(dirs, mod)
		if config.Fixtures != nil {
			if services := config.Fixtures(mod); services != "" {
				dirs = append(dirs, filepath.Dir(services))
			}
		}
	}

	// Try both sources in each.
	for _, dir := range dirs {
		for _, source := range []struct {
			file string
			read func(file string) ([]map[string]any, error)
		}{
			{filepath.Join(dir, "maps", config.Map+".vpk"), func(file string) ([]map[string]any, error) {
				return readMapArchive(file, config.Map)
			}},
			{filepath.Join(dir, DataDir, entityFixtureFile), readEntityFixture},
		} {
			found, err := source.read(source.file)
			switch {
			case os.IsNotExist(errors.Cause(err)):
			case err != nil:
				log("map entities: " + source.file + ": " + err.Error())
			case len(found) > 0:
				log("map entities: loaded " + strconv.Itoa(len(found)) + " from " + source.file)
				return found
			}
		}
	}
	return nil
}

// readMapArchive reads the entities of mapName from the map archive file: the
// lumps its world resource lists, or default_ents when it lists none.
func readMapArchive(file, mapName string) ([]map[string]any, error) {
	// Open the archive and list the world's lumps.
	archive, err := vpk.OpenArchive(file)
	if err != nil {
		return nil, err
	}
	var lumps []string
	if world, err := entitylump.Data(archive.ReadFile, path.Join("maps", mapName, "world.vwrld_c")); err == nil {
		lumps = entitylump.Lumps(world)
	}
	if len(lumps) == 0 {
		lumps = []string{path.Join("maps", mapName, "entities", "default_ents.vents_c")}
	}

	// Read every lump, refusing the archive if one does not read.
	var found []map[string]any
	for _, lump := range lumps {
		err := entitylump.Walk(archive.ReadFile, lump, func(keys map[string]any) {
			found = append(found, keys)
		})
		if err != nil {
			return nil, errors.Wrap(err, lump)
		}
	}
	return found, nil
}

// readEntityFixture reads the entities of the EntityFixture in file as a lump
// would store them.
func readEntityFixture(file string) ([]map[string]any, error) {
	// Read the fixture.
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	fixture := &EntityFixture{}
	if err := fixture.UnmarshalJSON(data); err != nil {
		return nil, err
	}

	// Give each entity its keyvalues, its own fields over any of the same name.
	var found []map[string]any
	for _, item := range fixture.GetEntities() {
		keys := map[string]any{}
		for key, value := range item.GetKeyvalues() {
			keys[key] = value
		}
		origin, angles := item.GetOrigin(), item.GetAngles()
		keys["targetname"] = item.GetTargetname()
		keys["classname"] = item.GetClassname()
		keys["origin"] = []any{origin.GetX(), origin.GetY(), origin.GetZ()}
		keys["angles"] = []any{angles.GetPitch(), angles.GetYaw(), angles.GetRoll()}
		found = append(found, keys)
	}
	return found, nil
}
