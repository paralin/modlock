package persist

import (
	"github.com/paralin/modlock/src/wasm"
	persistpb "github.com/paralin/modlock/src/wasm/persist"
)

// Players resolves a server slot to the SteamID64 of the player in it and
// the generation of their connection, and reports false for an empty slot.
// A host that does not learn generations reports zero, and every call
// naming that slot is refused: without the slot's generation a request made
// for a player who left would reach the next one.
type Players func(slot int32) (steamID uint64, generation uint32, ok bool)

// request is a persist call's decoded payload.
type request interface {
	// UnmarshalVT parses the payload's protobuf bytes into the request.
	UnmarshalVT([]byte) error
}

// decode parses payload into req, refusing a malformed call of method.
func decode(method string, payload []byte, req request) error {
	if req.UnmarshalVT(payload) != nil {
		return refuse("the persist %s request is malformed", method)
	}
	return nil
}

// Answer answers one call of the persist service from the mod manifest
// describes: its record types, its players and the store of its records. It
// returns the reply's bytes, or a Refusal for a call that breaks a rule or a
// bound. A call reaches a player's record only when it names the generation
// of the connection in the slot, so a Player a mod kept after its player left
// cannot reach the next player in the slot.
func Answer(store *Store, manifest *wasm.Manifest, players Players, method string, payload []byte) ([]byte, error) {
	s := &service{store: store, manifest: manifest, players: players}
	switch method {
	case "Get":
		return s.get(payload)
	case "GetMany":
		return s.getMany(payload)
	case "Update":
		return s.update(payload)
	default:
		return nil, refuse("the persist service has no method %s", method)
	}
}

// service answers the persist service's methods for one mod.
type service struct {
	// store keeps the mod's records.
	store *Store
	// manifest declares the mod's record types.
	manifest *wasm.Manifest
	// players finds the player in a slot.
	players Players
}

// get answers Get.
func (s *service) get(payload []byte) ([]byte, error) {
	// Read the request.
	req := &persistpb.GetRequest{}
	if err := decode("Get", payload, req); err != nil {
		return nil, err
	}

	// Answer with the record it names.
	record, err := s.record(req.GetType(), req.GetKey(), req.GetPlayer(), req.GetGeneration())
	if err != nil {
		return nil, err
	}
	return (&persistpb.GetReply{Record: record}).MarshalVT()
}

// getMany answers GetMany.
func (s *service) getMany(payload []byte) ([]byte, error) {
	// Check the request's bounds.
	req := &persistpb.GetManyRequest{}
	if err := decode("GetMany", payload, req); err != nil {
		return nil, err
	}
	slots, generations := req.GetPlayers(), req.GetGenerations()
	if len(slots) > ManyLimit {
		return nil, refuse("a persist GetMany reads up to %d players", ManyLimit)
	}
	if len(generations) != len(slots) {
		return nil, refuse("a persist GetMany names one connection generation for each player")
	}

	// Read each player's record.
	reply := &persistpb.GetManyReply{Records: make([]*persistpb.PlayerRecord, 0, len(slots))}
	for i, slot := range slots {
		record, err := s.record(req.GetType(), "", slot, generations[i])
		if err != nil {
			return nil, err
		}
		reply.Records = append(reply.Records, &persistpb.PlayerRecord{Player: slot, Record: record})
	}
	return reply.MarshalVT()
}

// update answers Update.
func (s *service) update(payload []byte) ([]byte, error) {
	// Read the request, and find whose record it changes.
	req := &persistpb.UpdateRequest{}
	if err := decode("Update", payload, req); err != nil {
		return nil, err
	}
	recordType, steamID, err := s.reach(req.GetType(), req.GetKey(), req.GetPlayer(), req.GetGeneration())
	if err != nil {
		return nil, err
	}

	// Apply the change, and answer with the record as it now is.
	record, repeated, err := s.store.Update(steamID, recordType, req.GetOps(), req.GetUpdateKey())
	if err != nil {
		return nil, err
	}
	return (&persistpb.UpdateReply{Record: record, Repeated: repeated}).MarshalVT()
}

// record reads the record a call reaches.
func (s *service) record(typeName, key string, slot int32, generation uint32) (*persistpb.Record, error) {
	recordType, steamID, err := s.reach(typeName, key, slot, generation)
	if err != nil {
		return nil, err
	}
	return s.store.Get(steamID, recordType)
}

// reach finds the record type and player a call reaches: only the declared
// record of the human who holds the slot, on the connection the call was made
// for.
func (s *service) reach(typeName, key string, slot int32, generation uint32) (*persistpb.RecordType, uint64, error) {
	// Find the declared record type and check the key.
	recordType := Find(s.manifest, typeName)
	if recordType == nil {
		return nil, 0, refuse("mod.json declares no persist record type %q", typeName)
	}
	if err := CheckKey(key); err != nil {
		return nil, 0, err
	}

	// Find the player, on the connection the call names.
	if generation == 0 {
		return nil, 0, refuse("a persist request names its player's connection generation; build the mod with this Modlock")
	}
	steamID, held, ok := s.players(slot)
	if !ok {
		return nil, 0, refuse("no player is in slot %d", slot)
	}
	if held != generation {
		return nil, 0, refuse("the player the request names left slot %d", slot)
	}
	return recordType, steamID, nil
}
