// Package persist holds the rules for the records a mod keeps for each
// player through the host's persist service: which record types a manifest
// may declare, and how an update's field operations change a record. A host
// that serves the service applies updates with Apply, so every host agrees
// on what an update does and what it refuses.
package persist

import (
	"fmt"
	"regexp"
	"slices"

	"github.com/paralin/modlock/src/wasm"
	persistpb "github.com/paralin/modlock/src/wasm/persist"
	"github.com/pkg/errors"
)

// Service is the name mods call the persist service by.
const Service = "persist"

const (
	// TypeLimit bounds the record types one mod declares.
	TypeLimit = 8
	// FieldLimit bounds the fields of one record type.
	FieldLimit = 32
	// RecordBytes bounds one record's encoded values.
	RecordBytes = 8 << 10
	// OpLimit bounds the operations of one update.
	OpLimit = 32
	// ManyLimit bounds the players one GetMany reads.
	ManyLimit = 16
	// RecentKeys is how many update keys a record remembers.
	RecentKeys = 64
	// UpdateKeyBytes bounds one update key.
	UpdateKeyBytes = 64
	// TagLimit bounds the members of one tags field.
	TagLimit = 256
	// TagBytes bounds one tag.
	TagBytes = 32
	// StringBytes is a string field's bound when it declares none.
	StringBytes = 64
	// StringLimit bounds what a string field may declare.
	StringLimit = 256
)

// namePattern matches a record type or field name.
var namePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,31}$`)

// Shorter names for the field kinds the rules below switch on.
const (
	kindCount  = persistpb.Field_KIND_COUNT
	kindNumber = persistpb.Field_KIND_NUMBER
	kindMax    = persistpb.Field_KIND_MAX
	kindString = persistpb.Field_KIND_STRING
	kindTags   = persistpb.Field_KIND_TAGS
)

// Refusal is the error of a call a host refuses: the call broke a rule of
// its record type or a bound, and the record is unchanged. Its text tells
// the mod's author which.
type Refusal string

// Error returns the refusal's text.
func (r Refusal) Error() string { return string(r) }

// refuse returns a Refusal of the formatted text.
func refuse(format string, args ...any) error {
	return Refusal(fmt.Sprintf(format, args...))
}

// Find returns the record type named name that manifest declares, or nil.
func Find(manifest *wasm.Manifest, name string) *persistpb.RecordType {
	for _, recordType := range manifest.GetPersist() {
		if recordType.GetName() == name {
			return recordType
		}
	}
	return nil
}

// Validate checks the record types manifest declares, and that it names the
// persist service exactly when it declares record types.
func Validate(manifest *wasm.Manifest) error {
	// Check the service and the types go together.
	types := manifest.GetPersist()
	named := slices.ContainsFunc(manifest.GetServices(), func(s *wasm.Service) bool { return s.GetName() == Service })
	switch {
	case named && len(types) == 0:
		return errors.New("mod.json names the persist service but declares no persist record types")
	case !named && len(types) != 0:
		return errors.New(`mod.json declares persist record types, so it also names {"name": "persist"} in services`)
	case len(types) > TypeLimit:
		return errors.Errorf("mod.json declares more than %d persist record types", TypeLimit)
	}

	// Check each type, and that no name is declared twice.
	seen := make(map[string]bool, len(types))
	for _, recordType := range types {
		if err := validate(recordType); err != nil {
			return err
		}
		name := recordType.GetName()
		if seen[name] {
			return errors.Errorf("mod.json declares persist record type %q twice", name)
		}
		seen[name] = true
	}
	return nil
}

// validate checks one declared record type.
func validate(recordType *persistpb.RecordType) error {
	// Check the name and the writers.
	name := recordType.GetName()
	if !namePattern.MatchString(name) {
		return errors.Errorf("persist record type %q name must be up to 32 letters, digits and underscores, starting with a letter", name)
	}
	switch recordType.GetWriters() {
	case persistpb.Writers_WRITERS_SERVERS, persistpb.Writers_WRITERS_PLAYERS:
	default:
		return errors.Errorf("persist record type %q writers must be WRITERS_SERVERS or WRITERS_PLAYERS", name)
	}

	// Check each field.
	fields := recordType.GetFields()
	if len(fields) == 0 || len(fields) > FieldLimit {
		return errors.Errorf("persist record type %q declares 1 to %d fields", name, FieldLimit)
	}
	for field, declared := range fields {
		if !namePattern.MatchString(field) {
			return errors.Errorf("persist record type %q field %q name must be up to 32 letters, digits and underscores, starting with a letter", name, field)
		}
		kind := declared.GetKind()
		if _, ok := persistpb.Field_Kind_name[int32(kind)]; !ok || kind == persistpb.Field_KIND_UNKNOWN {
			return errors.Errorf("persist record type %q field %q kind must be KIND_COUNT, KIND_NUMBER, KIND_MAX, KIND_STRING or KIND_TAGS", name, field)
		}
		if maxBytes := declared.GetMaxBytes(); maxBytes != 0 && (kind != kindString || maxBytes > StringLimit) {
			return errors.Errorf("persist record type %q field %q maxBytes is for a KIND_STRING field, up to %d", name, field, StringLimit)
		}
	}
	return nil
}

// CheckKey refuses a record key: each player has one record of each type
// until hosts set a bound for keyed records.
func CheckKey(key string) error {
	if key != "" {
		return refuse("persist records take no key yet; leave key empty")
	}
	return nil
}
