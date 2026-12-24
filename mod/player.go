package mod

import (
	"slices"
	"strconv"

	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/players"
)

// roster returns the player list the host last reported, or asks for it.
func roster() []*Connection {
	if held, _ := connections.snapshot(); held != nil {
		return held
	}
	held, _ := Players()
	return held
}

// Player addresses one connected player by their server slot. Two Players
// are equal only when they name the same connection: a person who takes a
// slot another left gets a different Player, so a map keyed by Player never
// hands the newcomer the entry of the one who left. PlayerOf makes one; the
// zero Player names nobody.
type Player struct {
	// slot identifies the player on the server.
	slot int32
	// tenure is one more than the number of connections the slot had lost
	// when the Player was made, so it is zero only in the zero Player.
	tenure uint32
}

// PlayerOf returns the Player of the connection that holds slot now, equal
// to every other Player made for that connection.
func PlayerOf(slot int32) Player {
	return Player{slot: slot, tenure: connections.tenureOf(slot)}
}

// Slot returns the server slot the player holds.
func (p Player) Slot() int32 {
	return p.slot
}

// Connection returns the player's connection: their name, Steam ID, whether
// they are a bot and whether they finished joining. It returns nil when
// nobody holds the slot.
func (p Player) Connection() *Connection {
	for _, connection := range roster() {
		if connection.GetPlayer() == p.slot {
			return connection
		}
	}
	return nil
}

// ConnectionOfSteamID returns the connection of the account with a Steam ID,
// or nil when it is not connected. Its GetPlayer is the slot of the Player to
// call.
func ConnectionOfSteamID(steamID uint64) *Connection {
	for _, connection := range roster() {
		if connection.GetSteamId() == steamID {
			return connection
		}
	}
	return nil
}

// Players lists the occupied player slots in slot order. It answers from the
// roster the host last reported, and asks the host until a report arrives.
func Players() ([]*Connection, error) {
	if held, _ := connections.snapshot(); held != nil {
		return slices.Clone(held), nil
	}
	response := &players.PlayersResponse{}
	if err := invoke("Players", &wasm.Empty{}, response); err != nil {
		return nil, err
	}
	return response.GetPlayers(), nil
}

// SettingOn returns the player's value of a switch setting the manifest
// declares.
func (p Player) SettingOn(key string) (bool, error) {
	value, err := p.Setting(key)
	return value == "true", err
}

// SettingNumber returns the player's value of a number setting the manifest
// declares.
func (p Player) SettingNumber(key string) (float64, error) {
	value, err := p.Setting(key)
	if err != nil {
		return 0, err
	}
	return strconv.ParseFloat(value, 64)
}

// connectionSet keeps the reported roster and distinguishes replacements in a slot.
type connectionSet struct {
	// roster is nil until the first host report, including an empty report.
	roster []*Connection
	// rosters counts reports so Cast settles each new list once.
	rosters uint64
	// generations records the last generation in each occupied slot.
	generations map[int32]uint32
	// tenures counts the connections each slot has lost since module start.
	tenures map[int32]uint32
}

// connections tracks the default module's connections.
var connections = connectionSet{tenures: map[int32]uint32{}}

// update publishes the list and ends each departed connection's tenure before callbacks.
func (c *connectionSet) update(event *PlayersChangedEvent) {
	// Keep the list.
	c.roster = event.GetPlayers()
	if c.roster == nil {
		c.roster = []*Connection{}
	}
	c.rosters++

	// End each tenure whose connection is gone, then note the new list's.
	current := make(map[int32]uint32, len(c.roster))
	for _, connection := range c.roster {
		current[connection.GetPlayer()] = connection.GetGeneration()
	}
	for slot, generation := range c.generations {
		if held, ok := current[slot]; !ok || held != generation {
			c.tenures[slot]++
		}
	}
	c.generations = current
}

// snapshot borrows the current list and revision until the next host entry.
func (c *connectionSet) snapshot() ([]*Connection, uint64) {
	return c.roster, c.rosters
}

// tenureOf returns the current connection tenure for slot.
func (c *connectionSet) tenureOf(slot int32) uint32 {
	return c.tenures[slot] + 1
}
