package mod

import (
	"errors"

	persistpb "github.com/paralin/modlock/src/wasm/persist"
)

// persistService names the host service that keeps players' records.
const persistService = "persist"

// ErrPlayerLeft refuses a persist call for a Player whose connection has
// left the server, such as one a mod kept after the player went. The slot
// may hold another player by then, whose record the call must not reach.
var ErrPlayerLeft = errors.New("persist: the player left; their Player no longer names a connection")

// callPersist starts one call of the persist service; a test replaces it to
// see what is sent.
var callPersist = CallServiceLater

// generation returns the connection generation p was made for, or
// ErrPlayerLeft when p no longer names the slot's connection. The host
// checks it again, so a call started just before the player left still
// cannot reach the next player in the slot.
func (p Player) generation() (uint32, error) {
	if p.tenure == 0 || p.tenure != connections.tenureOf(p.slot) {
		return 0, ErrPlayerLeft
	}
	connection := p.Connection()
	if connection == nil || connection.GetGeneration() == 0 {
		return 0, ErrPlayerLeft
	}
	return connection.GetGeneration(), nil
}

// PersistRecord is one player's record of a type the manifest declares under
// persist: each field written so far, by name.
type PersistRecord = persistpb.Record

// PersistOp is one change to one field of a record.
type PersistOp = persistpb.Op

// PersistAdd adds n to a count or number field; a count takes only a whole
// number from zero up.
func PersistAdd(field string, n float64) *PersistOp {
	return &PersistOp{Field: field, Op: &persistpb.Op_Add{Add: n}}
}

// PersistMax raises a number or max field to n when n is higher.
func PersistMax(field string, n float64) *PersistOp {
	return &PersistOp{Field: field, Op: &persistpb.Op_Max{Max: n}}
}

// PersistMin lowers a number field to n when n is lower.
func PersistMin(field string, n float64) *PersistOp {
	return &PersistOp{Field: field, Op: &persistpb.Op_Min{Min: n}}
}

// PersistSetNumber sets a count or number field to n.
func PersistSetNumber(field string, n float64) *PersistOp {
	return &PersistOp{Field: field, Op: &persistpb.Op_Set{Set: &persistpb.Value{Value: &persistpb.Value_Number{Number: n}}}}
}

// PersistSetText sets a string field to text.
func PersistSetText(field, text string) *PersistOp {
	return &PersistOp{Field: field, Op: &persistpb.Op_Set{Set: &persistpb.Value{Value: &persistpb.Value_Text{Text: text}}}}
}

// PersistInsert adds tag to a tags field.
func PersistInsert(field, tag string) *PersistOp {
	return &PersistOp{Field: field, Op: &persistpb.Op_Insert{Insert: tag}}
}

// PersistRemove takes tag from a tags field.
func PersistRemove(field, tag string) *PersistOp {
	return &PersistOp{Field: field, Op: &persistpb.Op_Remove{Remove: tag}}
}

// GetRecord reads the player's record of recordType over the host's persist
// service; done runs in a later frame with the record, empty for one never
// written, or the error that refused the read. A Player kept after its
// player left is refused at once with ErrPlayerLeft.
func (p Player) GetRecord(recordType string, done func(*PersistRecord, error)) {
	// Ask for the record of the player's live connection.
	generation, err := p.generation()
	request := &persistpb.GetRequest{Player: p.Slot(), Type: recordType, Generation: generation}
	reply := &persistpb.GetReply{}
	askPersist("Get", request, reply, err, func(err error) {
		if err != nil {
			done(nil, err)
			return
		}
		done(recordOf(reply.GetRecord()), nil)
	})
}

// UpdateRecord changes the player's record of recordType by ops, which the
// host applies all or none, so two servers that update one record at once
// both land. With a key, such as a round's, an update the host already took
// is left out and done hears repeated. An update with a PersistAdd needs a
// key, since a resend without one would count twice; the host refuses it
// otherwise. done runs in a later frame and may be nil. A Player kept after
// its player left is refused at once with ErrPlayerLeft, changing nothing.
func (p Player) UpdateRecord(recordType string, ops []*PersistOp, key string, done func(record *PersistRecord, repeated bool, err error)) {
	// Let a caller that wants no answer pass nil.
	if done == nil {
		done = func(*PersistRecord, bool, error) {}
	}

	// Send the change, and log a refusal, which such a caller never hears.
	generation, err := p.generation()
	request := &persistpb.UpdateRequest{Player: p.Slot(), Type: recordType, Ops: ops, UpdateKey: key, Generation: generation}
	reply := &persistpb.UpdateReply{}
	askPersist("Update", request, reply, err, func(err error) {
		if err != nil {
			Log("persist ", recordType, " update: ", err)
			done(nil, false, err)
			return
		}
		done(recordOf(reply.GetRecord()), reply.GetRepeated(), nil)
	})
}

// askPersist calls the persist service's method with request and runs done
// once its answer fills reply, or with the error that ended the call. It
// sends nothing when refused, the error from naming the request's player, is
// set.
func askPersist(method string, request, reply message, refused error, done func(error)) {
	// End a call that cannot be sent at once.
	if refused != nil {
		done(refused)
		return
	}
	data, err := request.MarshalVT()
	if err != nil {
		done(err)
		return
	}

	// Decode the answer when it comes.
	callPersist(persistService, method, data, 0, func(answer []byte, err error) {
		if err == nil {
			err = reply.UnmarshalVT(answer)
		}
		done(err)
	})
}

// recordOf returns record, or an empty one.
func recordOf(record *PersistRecord) *PersistRecord {
	if record == nil {
		return &PersistRecord{}
	}
	return record
}
