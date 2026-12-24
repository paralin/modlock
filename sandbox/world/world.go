// Package world holds the entities of a sandbox session, the map's and the
// ones its mods create, and answers the host calls that find, read, change,
// create and remove them. Nothing here is drawn or simulated.
//
// Each mod owns what it creates, as on the host: only it can hide or remove an
// entity it made, and it loses all of them when it unloads.
package world

import (
	"maps"
	"slices"

	"github.com/paralin/modlock/sandbox/hostcall"
	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/entities"
	"github.com/paralin/modlock/src/wasm/npcs"
	objectspb "github.com/paralin/modlock/src/wasm/objects"
)

// World is one session's entities. It is not safe for concurrent use.
type World struct {
	// index finds every entity, whoever made it.
	index *index
	// mods holds each mod's part of the world, by slug.
	mods map[string]*modWorld
}

// New returns a world of the map's entities, each given as the keyvalues a
// compiled entity lump stores. The world keeps the maps it is given.
func New(mapEntities []map[string]any) *World {
	w := &World{index: newIndex(), mods: map[string]*modWorld{}}
	for _, keys := range mapEntities {
		w.index.add(newMapEntity(keys))
	}
	return w
}

// calls holds what answers each host call on the world, by method.
var calls = map[string]hostcall.Handler[*modWorld]{
	// Find entities and read or write their fields.
	"FindEntities":       hostcall.Handle((*modWorld).findEntities),
	"FindEntitiesByName": hostcall.Handle((*modWorld).findEntitiesByName),
	"EntityPosition":     hostcall.Handle((*modWorld).entityPosition),
	"EntityName":         hostcall.Handle((*modWorld).entityName),
	"EntityClass":        hostcall.Handle((*modWorld).entityClass),
	"ReadField":          hostcall.Handle((*modWorld).readField),
	"ReadFieldList":      hostcall.Handle((*modWorld).readFieldList),
	"WriteField":         hostcall.Handle((*modWorld).writeField),
	"WriteFieldList":     hostcall.Handle((*modWorld).writeFieldList),
	"FireInput":          hostcall.Handle((*modWorld).fireInput),

	// Create, move, hide and remove any entity.
	"CreateEntity":     hostcall.Handle((*modWorld).createEntity),
	"MoveEntity":       hostcall.Handle((*modWorld).moveEntity),
	"SetEntityHidden":  hostcall.Handle((*modWorld).setEntityHidden),
	"ShowEntityOnlyTo": hostcall.Handle((*modWorld).showEntityOnlyTo),
	"ShowEntityToAll":  hostcall.Handle((*modWorld).showEntityToAll),
	"RemoveEntity": hostcall.Handle(func(m *modWorld, request *entities.EntityRequest) (hostcall.Message, error) {
		return m.remove(request.GetEntity())
	}),

	// Do the same for a unit or a pickup.
	"SpawnNpc":      hostcall.Handle((*modWorld).spawnNpc),
	"MoveNpc":       hostcall.Handle((*modWorld).moveNpc),
	"CreatePickup":  hostcall.Handle((*modWorld).createPickup),
	"PickupPresent": hostcall.Handle((*modWorld).pickupPresent),
	"RemoveNpc": hostcall.Handle(func(m *modWorld, request *npcs.NpcRequest) (hostcall.Message, error) {
		return m.remove(request.GetNpc())
	}),
	"RemovePickup": hostcall.Handle(func(m *modWorld, request *entities.PickupRequest) (hostcall.Message, error) {
		return m.remove(request.GetPickup())
	}),

	// Do the same for an object: a model, particle, text or fog volume.
	"CreateModel":    hostcall.Handle((*modWorld).createModel),
	"CreateText":     hostcall.Handle((*modWorld).createText),
	"CreateParticle": hostcall.Handle((*modWorld).createParticle),
	"CreateFog":      hostcall.Handle((*modWorld).createFog),
	"MoveObject":     hostcall.Handle((*modWorld).moveObject),
	"SetText":        hostcall.Handle((*modWorld).setText),
	"RemoveObject":   hostcall.Handle((*modWorld).removeObject),
	"ObjectEntity":   hostcall.Handle((*modWorld).objectEntity),
	"SetObjectHidden": hostcall.Handle(func(m *modWorld, request *objectspb.SetObjectHiddenRequest) (hostcall.Message, error) {
		return m.limitObject(request.GetObject(), nil)
	}),
	"ShowObjectOnlyTo": hostcall.Handle(func(m *modWorld, request *objectspb.ShowObjectOnlyToRequest) (hostcall.Message, error) {
		return m.limitObject(request.GetObject(), request.GetPlayers())
	}),
	"ShowObjectToAll": hostcall.Handle(func(m *modWorld, request *objectspb.ObjectRequest) (hostcall.Message, error) {
		return m.limitObject(request.GetObject(), nil)
	}),
}

// Answer answers a host call from the mod manifest describes, or returns nil
// for a method that is not the world's.
func (w *World) Answer(manifest *wasm.Manifest, call *wasm.Call) *wasm.Reply {
	// Find what answers the method.
	handle := calls[call.GetMethod()]
	if handle == nil {
		return nil
	}

	// Answer it for the mod, whose part of the world starts empty.
	slug := manifest.GetSlug()
	mod := w.mods[slug]
	if mod == nil {
		mod = &modWorld{index: w.index, addon: contentAddon(manifest), placed: map[uint32]placedKind{}}
		w.mods[slug] = mod
	}
	return handle(mod, call)
}

// contentAddon is the mod's content addon, which {addon} expands to: the
// manifest's own name, or slug-version when it names none.
func contentAddon(manifest *wasm.Manifest) string {
	if addon := manifest.GetContentAddon(); addon != "" {
		return addon
	}
	return manifest.GetSlug() + "-" + manifest.GetVersion()
}

// Taken is one mod's part of a world after Take, which Restore can put back.
type Taken struct {
	// slug names the mod.
	slug string
	// mod is the mod's part, or nil when it had none.
	mod *modWorld
	// entities holds the mod's entities that were still live, by handle.
	entities map[uint32]*entity
}

// Take removes everything the mod slug placed, as the host clears an unloading
// mod, and returns it.
func (w *World) Take(slug string) *Taken {
	taken := &Taken{slug: slug, mod: w.mods[slug], entities: map[uint32]*entity{}}
	if taken.mod == nil {
		return taken
	}
	delete(w.mods, slug)
	for handle := range taken.mod.placed {
		if removed := w.index.remove(handle); removed != nil {
			taken.entities[handle] = removed
		}
	}
	return taken
}

// Restore puts back what Take removed under the same handles, in handle order,
// so a lookup lists the entities as they were created.
func (w *World) Restore(taken *Taken) {
	if taken.mod == nil {
		return
	}
	w.mods[taken.slug] = taken.mod
	for _, handle := range slices.Sorted(maps.Keys(taken.entities)) {
		w.index.restore(handle, taken.entities[handle])
	}
}
