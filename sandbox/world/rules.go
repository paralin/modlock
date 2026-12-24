package world

import (
	"strings"

	"github.com/pkg/errors"
)

// The first four checks copy the host's entity rules in
// src/wasm/entity_rules.cc, lists and wording, and change only with them. They
// refuse what runs console lines, or loads entities and scripts, where no check
// of the mod's calls sees it. The last two copy the resource checks in
// src/render/world_effect_game_factory.cc.

// checkClass refuses a designer class a mod may not create or send inputs to.
func checkClass(designer string) error {
	name := strings.ToLower(designer)
	switch name {
	case "point_servercommand", "point_clientcommand", "point_broadcastclientcommand",
		"point_commentary_node", "logic_script", "point_prefab":
		return errors.New(name + " runs console lines or loads entities past a mod's checks, which a mod may not use")
	}
	return nil
}

// checkKeyValue refuses a spawn key value a mod may not set, in any case.
func checkKeyValue(key string) error {
	name := strings.ToLower(key)
	if name == "vscripts" || name == "precommands" || name == "postcommands" || strings.HasSuffix(name, "_script_func") {
		return errors.New("key value " + name + " names a console line or a script, which a mod may not set")
	}
	return nil
}

// checkField refuses a schema field a mod may not write, in any case.
func checkField(field string) error {
	switch strings.ToLower(field) {
	case "m_iszprivatevscripts", "m_iszprecommands", "m_iszpostcommands":
		return errors.New("field " + field + " names a console line or a script, which a mod may not write")
	}
	return nil
}

// checkInput refuses an input a mod may not send to any entity, in any case.
func checkInput(input string) error {
	name := strings.ToLower(input)
	switch name {
	case "addoutput", "runscriptcode", "runscriptfile", "callscriptfunction",
		"callprivatescriptfunction", "callglobalscriptfunction":
		return errors.New("input " + name + " rewires an entity or runs a script, which a mod may not send")
	}
	return nil
}

// checkModel refuses a resource that is not a model in the game's files.
func checkModel(resource string) error {
	if !strings.HasPrefix(resource, "models/") || !strings.HasSuffix(resource, ".vmdl") || strings.Contains(resource, "..") {
		return errors.New("model resource must be a game-relative models/*.vmdl path")
	}
	return nil
}

// checkParticle refuses a resource that is not a particle in the game's files,
// or whose path holds a character the host does not take.
func checkParticle(resource string) error {
	foreign := strings.ContainsFunc(resource, func(c rune) bool {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
			return false
		}
		return !strings.ContainsRune("/_-.", c)
	})
	if foreign || !strings.HasPrefix(resource, "particles/") || !strings.HasSuffix(resource, ".vpcf") || strings.Contains(resource, "..") {
		return errors.New("particle resource must be a game-relative particles/*.vpcf path")
	}
	return nil
}
