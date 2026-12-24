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

// target is a request that names one player's record.
type target interface {
	// GetType returns the record type's name.
	GetType() string
	// GetKey returns the record's key.
	GetKey() string
	// GetPlayer returns the player's slot.
	GetPlayer() int32
	// GetGeneration returns the generation of the player's connection.
	GetGeneration() uint32
}

// reach returns the record type and player req names: only a declared record
// of the player who holds the slot, on the connection the request was made for.
func reach(manifest *wasm.Manifest, players Players, req target) (*persistpb.RecordType, uint64, error) {
	// Find the declared record type and check the key.
	recordType := Find(manifest, req.GetType())
	if recordType == nil {
		return nil, 0, refuse("mod.json declares no persist record type %q", req.GetType())
	}
	if err := CheckKey(req.GetKey()); err != nil {
		return nil, 0, err
	}

	// Find the player, still on the connection the request names.
	if req.GetGeneration() == 0 {
		return nil, 0, refuse("a persist request names its player's connection generation; build the mod with this Modlock")
	}
	steamID, held, ok := players(req.GetPlayer())
	if !ok {
		return nil, 0, refuse("no player is in slot %d", req.GetPlayer())
	}
	if held != req.GetGeneration() {
		return nil, 0, refuse("the player the request names left slot %d", req.GetPlayer())
	}
	return recordType, steamID, nil
}

// CheckKey refuses a record key: each player has one record of each type
// until hosts set a bound for keyed records.
func CheckKey(key string) error {
	if key != "" {
		return refuse("persist records take no key yet; leave key empty")
	}
	return nil
}

// decode parses payload into req, refusing a malformed call of method.
func decode(method string, payload []byte, req interface{ UnmarshalVT([]byte) error }) error {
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
	// get reads the record req names.
	get := func(req *persistpb.GetRequest) (*persistpb.Record, error) {
		recordType, steamID, err := reach(manifest, players, req)
		if err != nil {
			return nil, err
		}
		return store.Get(steamID, recordType)
	}

	// Answer the method.
	switch method {
	case "Get":
		req := &persistpb.GetRequest{}
		if err := decode(method, payload, req); err != nil {
			return nil, err
		}
		record, err := get(req)
		if err != nil {
			return nil, err
		}
		return (&persistpb.GetReply{Record: record}).MarshalVT()
	case "GetMany":
		// Check that the lists of slots and generations fit together.
		req := &persistpb.GetManyRequest{}
		if err := decode(method, payload, req); err != nil {
			return nil, err
		}
		slots, generations := req.GetPlayers(), req.GetGenerations()
		if len(slots) > ManyLimit {
			return nil, refuse("a persist GetMany reads up to %d players", ManyLimit)
		}
		if len(generations) != len(slots) {
			return nil, refuse("a persist GetMany names one connection generation for each player")
		}

		// Read each player's record as Get does.
		reply := &persistpb.GetManyReply{}
		for i, slot := range slots {
			record, err := get(&persistpb.GetRequest{Type: req.GetType(), Player: slot, Generation: generations[i]})
			if err != nil {
				return nil, err
			}
			reply.Records = append(reply.Records, &persistpb.PlayerRecord{Player: slot, Record: record})
		}
		return reply.MarshalVT()
	case "Update":
		// Find the record, then change it.
		req := &persistpb.UpdateRequest{}
		if err := decode(method, payload, req); err != nil {
			return nil, err
		}
		recordType, steamID, err := reach(manifest, players, req)
		if err != nil {
			return nil, err
		}
		record, repeated, err := store.Update(steamID, recordType, req.GetOps(), req.GetUpdateKey())
		if err != nil {
			return nil, err
		}
		return (&persistpb.UpdateReply{Record: record, Repeated: repeated}).MarshalVT()
	}
	return nil, refuse("the persist service has no method %s", method)
}
