package sandbox

import (
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/effects"
	"github.com/paralin/modlock/src/wasm/entities"
	"github.com/paralin/modlock/src/wasm/fields"
	"github.com/paralin/modlock/src/wasm/npcs"
	objectspb "github.com/paralin/modlock/src/wasm/objects"
	"github.com/paralin/modlock/src/wasm/players"
	"github.com/paralin/modlock/src/wasm/ui"
	"github.com/pkg/errors"
)

// caller is the mod instance that makes a host call.
type caller struct {
	// build is the mod's build.
	build *Build
	// calls holds the instance's started service calls.
	calls *serviceCalls
}

// slug returns the calling mod's slug.
func (c *caller) slug() string {
	return c.build.Manifest.GetSlug()
}

// method answers one host call with a response, nil for none, or an error,
// whose text the mod receives.
type method func(s *Sandbox, from *caller, call *wasm.Call) (message, error)

// decoded is a pointer to a request T that decodes itself.
type decoded[T any] interface {
	*T
	message
}

// on returns the method that decodes its request for answer.
func on[T any, P decoded[T]](answer func(s *Sandbox, from *caller, request P) (message, error)) method {
	return func(s *Sandbox, from *caller, call *wasm.Call) (message, error) {
		request := P(new(T))
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return nil, errors.Errorf("the %s request is malformed", call.GetMethod())
		}
		return answer(s, from, request)
	}
}

// do returns the method that decodes its request for act, which answers
// nothing.
func do[T any, P decoded[T]](act func(s *Sandbox, from *caller, request P) error) method {
	return on(func(s *Sandbox, from *caller, request P) (message, error) {
		return nil, act(s, from, request)
	})
}

// tell returns the method that decodes its request for show, which cannot
// fail: a request that does not decode shows nothing.
func tell[T any, P decoded[T]](show func(s *Sandbox, from *caller, request P)) method {
	return func(s *Sandbox, from *caller, call *wasm.Call) (message, error) {
		request := P(new(T))
		if request.UnmarshalVT(call.GetRequest()) == nil {
			show(s, from, request)
		}
		return nil, nil
	}
}

// methods answers each host call the sandbox knows, by the call's method.
var methods = map[string]method{
	// What the player would see and the server log would show.
	"Log": tell(func(s *Sandbox, from *caller, r *wasm.LogRequest) { s.log(from.slug(), r.GetMessage()) }),
	"ServerCommand": tell(func(s *Sandbox, from *caller, r *wasm.ServerCommandRequest) {
		s.log(from.slug(), "server command: "+r.GetCommand())
	}),
	"Chat": tell(func(s *Sandbox, from *caller, r *effects.ChatRequest) {
		s.message(from.slug(), r.GetPlayer(), control.MessageKind_MESSAGE_KIND_CHAT, "", r.GetText())
	}),
	"CenterText": tell(func(s *Sandbox, from *caller, r *effects.CenterTextRequest) {
		s.message(from.slug(), r.GetPlayer(), control.MessageKind_MESSAGE_KIND_CENTER, "", r.GetText())
	}),
	"Announce": tell(func(s *Sandbox, from *caller, r *effects.AnnounceRequest) {
		s.message(from.slug(), r.GetPlayer(), control.MessageKind_MESSAGE_KIND_ANNOUNCEMENT, r.GetTitle(), r.GetText())
	}),
	"Ui": tell(func(s *Sandbox, from *caller, r *ui.UiRequest) {
		change := &control.UiChanged{Mod: from.slug(), Slot: r.GetPlayer(), Change: r.GetChange()}
		s.event(&control.HostEvent{Body: &control.HostEvent_Ui{Ui: change}})
	}),

	// The roster and its stand-in pawns.
	"Players": func(s *Sandbox, _ *caller, _ *wasm.Call) (message, error) {
		return &players.PlayersResponse{Players: s.roster.connections()}, nil
	},
	"Pawns":         func(s *Sandbox, _ *caller, _ *wasm.Call) (message, error) { return s.allPawns(), nil },
	"Pawn":          on((*Sandbox).pawnOf),
	"AddBot":        on((*Sandbox).addBot),
	"RemoveBot":     do((*Sandbox).removeBot),
	"SelectHero":    on((*Sandbox).selectHero),
	"ChangeTeam":    do((*Sandbox).changeTeam),
	"Spectate":      do((*Sandbox).spectate),
	"Kill":          do((*Sandbox).killPlayer),
	"Respawn":       do((*Sandbox).respawn),
	"Teleport":      do((*Sandbox).teleport),
	"MovePlayer":    do((*Sandbox).movePlayer),
	"WatchMovement": do((*Sandbox).watchMovement),

	// The map's entities and those a mod creates.
	"FindEntities": on(func(s *Sandbox, _ *caller, r *entities.FindEntitiesRequest) (message, error) {
		return &entities.EntitiesResponse{Entities: s.entities.byClass[r.GetClassName()]}, nil
	}),
	"FindEntitiesByName": on(func(s *Sandbox, _ *caller, r *entities.FindEntitiesByNameRequest) (message, error) {
		return &entities.EntitiesResponse{Entities: s.entities.byName[r.GetName()]}, nil
	}),
	"EntityPosition": onEntity(func(entity *mapEntity) message {
		return &entities.EntityPositionResponse{Placement: &entities.EntityPlacement{
			Position: copyVec3(entity.position),
			Facing:   copyAngles(entity.facing),
		}}
	}),
	"EntityName": onEntity(func(entity *mapEntity) message { return &entities.EntityNameResponse{Name: entity.name} }),
	"EntityClass": onEntity(func(entity *mapEntity) message {
		return &entities.EntityClassResponse{Name: &entities.EntityClassName{DesignerName: entity.class}}
	}),
	"ReadField": on(func(s *Sandbox, _ *caller, r *fields.ReadFieldRequest) (message, error) {
		return s.entities.readField(r)
	}),
	"ReadFieldList": on(func(s *Sandbox, _ *caller, r *fields.ReadFieldRequest) (message, error) {
		return s.entities.readFieldList(r)
	}),
	"WriteField":     do((*Sandbox).writeField),
	"WriteFieldList": do((*Sandbox).writeFieldList),
	"CreateEntity":   on((*Sandbox).createEntity),
	"SpawnNpc":       on((*Sandbox).spawnNpc),
	"CreatePickup":   on((*Sandbox).createPickup),
	"PickupPresent":  on((*Sandbox).pickupPresent),
	"MoveEntity":     do((*Sandbox).moveEntity),
	"MoveNpc":        on((*Sandbox).moveNpc),
	"RemoveEntity":   on((*Sandbox).removeEntity),
	"RemoveNpc": on(func(s *Sandbox, from *caller, r *npcs.NpcRequest) (message, error) {
		return s.removePlaced(from, r.GetNpc())
	}),
	"RemovePickup": on(func(s *Sandbox, from *caller, r *entities.PickupRequest) (message, error) {
		return s.removePlaced(from, r.GetPickup())
	}),
	"SetEntityHidden": do(func(s *Sandbox, from *caller, r *entities.SetEntityHiddenRequest) error {
		return s.limitEntity(from, r.GetEntity(), nil)
	}),
	"ShowEntityOnlyTo": do(func(s *Sandbox, from *caller, r *entities.ShowEntityOnlyToRequest) error {
		return s.limitEntity(from, r.GetEntity(), r.GetPlayers())
	}),
	"ShowEntityToAll": do(func(s *Sandbox, from *caller, r *entities.EntityRequest) error {
		return s.limitEntity(from, r.GetEntity(), nil)
	}),
	"FireInput":      on((*Sandbox).fireInput),

	// The models, particles, text and fog a mod places.
	"CreateModel":    on((*Sandbox).createModel),
	"CreateText":     on((*Sandbox).createText),
	"CreateParticle": on((*Sandbox).createParticle),
	"CreateFog":      on((*Sandbox).createFog),
	"MoveObject":     do((*Sandbox).moveObject),
	"SetText":        do((*Sandbox).setText),
	"SetObjectHidden": do(func(s *Sandbox, from *caller, r *objectspb.SetObjectHiddenRequest) error {
		return s.limitObject(from, r.GetObject(), nil)
	}),
	"ShowObjectOnlyTo": do(func(s *Sandbox, from *caller, r *objectspb.ShowObjectOnlyToRequest) error {
		return s.limitObject(from, r.GetObject(), r.GetPlayers())
	}),
	"ShowObjectToAll": do(func(s *Sandbox, from *caller, r *objectspb.ObjectRequest) error {
		return s.limitObject(from, r.GetObject(), nil)
	}),
	"RemoveObject":   do((*Sandbox).removeObject),
	"ObjectEntity":   on((*Sandbox).objectEntity),

	// What the session keeps for a mod and its player.
	"PlayerSetting":    on((*Sandbox).setting),
	"SetPlayerSetting": tell((*Sandbox).setSetting),
	"AddMetric":        tell((*Sandbox).addMetric),
	"Handoff": do(func(s *Sandbox, from *caller, r *wasm.HandoffRequest) error {
		return s.setHandoff(handoffKey{mod: from.slug()}, player.GetPlayer(), r.GetText())
	}),
	"PlayerHandoff": do(func(s *Sandbox, from *caller, r *wasm.HandoffPlayerRequest) error {
		return s.setHandoff(handoffKey{mod: from.slug(), player: true}, r.GetPlayer(), r.GetText())
	}),
	"HandedOff": func(s *Sandbox, from *caller, _ *wasm.Call) (message, error) {
		return &wasm.HandedOffResponse{Text: s.handoff[handoffKey{mod: from.slug()}]}, nil
	},
	"PlayerHandedOff": on(func(s *Sandbox, from *caller, r *players.PlayerRequest) (message, error) {
		if r.GetPlayer() != player.GetPlayer() {
			return nil, nil
		}
		return &wasm.HandedOffResponse{Text: s.handoff[handoffKey{mod: from.slug(), player: true}]}, nil
	}),
	"ReadFile": on(func(s *Sandbox, from *caller, r *wasm.ReadFileRequest) (message, error) {
		text, found, err := s.files(from).Read(r.GetPath())
		if err != nil || !found {
			return nil, err
		}
		return &wasm.ReadFileResponse{Text: &text}, nil
	}),
	"ReadFileBytes": on(func(s *Sandbox, from *caller, r *wasm.ReadFileRequest) (message, error) {
		text, found, err := s.files(from).Read(r.GetPath())
		if err != nil || !found {
			return nil, err
		}
		return &wasm.ReadFileBytesResponse{Data: []byte(text)}, nil
	}),
	"WriteFile": do(func(s *Sandbox, from *caller, r *wasm.WriteFileRequest) error {
		return s.files(from).Write(r.GetPath(), r.GetText())
	}),

	// The services a mod calls.
	"CallService": on(func(s *Sandbox, from *caller, r *wasm.ServiceCall) (message, error) {
		payload, _, err := s.callService(from.build, r)
		if err != nil {
			return nil, err
		}
		return &wasm.ServiceReply{Payload: payload}, nil
	}),
	"StartServiceCall": on((*Sandbox).startServiceCall),
}

// onEntity returns the method that describes the live entity its request
// names.
func onEntity(describe func(entity *mapEntity) message) method {
	return on(func(s *Sandbox, _ *caller, r *entities.EntityRequest) (message, error) {
		entity, err := s.entities.live(r.GetEntity())
		if err != nil {
			return nil, err
		}
		return describe(entity), nil
	})
}

// answer answers a host call from the mod build describes. It reports what
// the player would see or what the server log would show, names the stand-in
// player, keeps the player's settings, refuses service calls as a host
// without extensions does, and answers the rest empty, as for a player
// without a hero.
func (s *Sandbox) answer(build *Build, calls *serviceCalls, call *wasm.Call) *wasm.Reply {
	// Answer a method the sandbox does not know empty.
	handle := methods[call.GetMethod()]
	if handle == nil {
		return &wasm.Reply{}
	}

	// Reply with its error or its response.
	response, err := handle(s, &caller{build: build, calls: calls}, call)
	if err != nil {
		return &wasm.Reply{Error: err.Error()}
	}
	if response == nil {
		return &wasm.Reply{}
	}
	data, _ := response.MarshalVT()
	return &wasm.Reply{Response: data}
}
