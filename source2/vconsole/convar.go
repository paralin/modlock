package vconsole

import (
	"encoding/binary"
	"math"
	"strconv"
	"strings"

	"github.com/paralin/modlock/source2/kv3"
	"github.com/pkg/errors"
)

// The flags that hide a variable or command from a player's console.
const (
	// FlagDevelopmentOnly marks an entry for development builds.
	FlagDevelopmentOnly = 1 << 1
	// FlagDefensive marks an entry the game shows only in its tools mode.
	FlagDefensive = 1 << 32
)

// ConVar is a console variable or command the game listed.
type ConVar struct {
	// Name is the name as the game spells it. Names ignore case.
	Name string
	// Flags are the engine's FCVAR bits.
	Flags uint64
	// Value is the current value, or empty for a command.
	Value string
	// Default is the default value, or empty for a command.
	Default string
	// Min is the lowest value, or empty.
	Min string
	// Max is the highest value, or empty.
	Max string
	// Help describes the entry.
	Help string
	// Command is set for a command, which has no value.
	Command bool
	// Enum names the values an enumerated variable takes.
	Enum []string
	// Valued is set when the game sent the value. Older builds list names
	// and ranges alone.
	Valued bool
}

// Hidden reports whether the game hides the entry from a player's console,
// so setting it may do nothing.
func (c *ConVar) Hidden() bool {
	return c.Flags&(FlagDevelopmentOnly|FlagDefensive) != 0
}

// parseConVars reads a TagConVars payload: KeyValues3 that holds every entry
// on connect, and the changed one afterwards. A key a build leaves out reads
// as empty.
func parseConVars(payload []byte) ([]ConVar, error) {
	// Decode the list.
	value, err := kv3.Decode(payload)
	if err != nil {
		return nil, errors.Wrap(err, "decode the variable list")
	}
	root, _ := value.(map[string]any)
	details, ok := root["m_vecDetails"].([]any)
	if !ok {
		return nil, errors.New("the variable list has no m_vecDetails")
	}

	// Read each entry.
	vars := make([]ConVar, 0, len(details))
	for _, detail := range details {
		entry, _ := detail.(map[string]any)
		str := func(key string) string {
			value, _ := entry[key].(string)
			return value
		}
		command, _ := entry["m_bCommand"].(bool)
		found := ConVar{
			Name:    str("m_szName"),
			Flags:   unsigned(entry["m_nFlags"]),
			Value:   str("m_szValue"),
			Default: str("m_szDefault"),
			Min:     str("m_szMin"),
			Max:     str("m_szMax"),
			Help:    str("m_szHelpString"),
			Command: command,
			Valued:  !command,
		}
		for _, member := range kv3.List(entry["m_vecEnum"]) {
			if member, ok := member.(map[string]any); ok {
				name, _ := member["m_szName"].(string)
				found.Enum = append(found.Enum, name)
			}
		}
		vars = append(vars, found)
	}
	return vars, nil
}

// unsigned returns a decoded KeyValues3 integer.
func unsigned(value any) uint64 {
	switch value := value.(type) {
	case int64:
		return uint64(value)
	case uint64:
		return value
	default:
		return 0
	}
}

// parseConVar reads a TagConVar payload, whose length tells which of two
// layouts holds the range.
func parseConVar(payload []byte) (ConVar, error) {
	// Read the range and the flag bits, which follow the parts both share.
	var found ConVar
	var bits byte
	switch len(payload) {
	case 81:
		// The range is two floats, both zero for none.
		low := math.Float32frombits(binary.BigEndian.Uint32(payload[72:]))
		high := math.Float32frombits(binary.BigEndian.Uint32(payload[76:]))
		if low != 0 || high != 0 {
			found.Min, found.Max = number(float64(low)), number(float64(high))
		}
		bits = payload[80]
	case 201:
		found.Min, found.Max, bits = text(payload[72:136]), text(payload[136:200]), payload[200]
	default:
		return ConVar{}, errors.Errorf("a variable has the unknown size %d", len(payload))
	}

	// Read the name and the engine's flags.
	found.Name = text(payload[:64])
	found.Flags = binary.BigEndian.Uint64(payload[64:])
	found.Command = bits&1 != 0
	return found, nil
}

// number formats a number for the console.
func number(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 32)
}

// key is a variable's name as this package looks it up.
func key(name string) string { return strings.ToLower(name) }
