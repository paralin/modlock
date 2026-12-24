package starter

// goMain is a new Go mod's main.go.
const goMain = `// Command {{slug}} is a Modlock mod.
package main

import (
	"time"

	"github.com/paralin/modlock/mod"
	"github.com/paralin/modlock/mod/console"
)

// init registers the mod's handlers before the server starts it.
func init() {
	// Set the server up when the mod starts: no troopers in the lanes or
	// creeps in the jungle, and any number of players on the same hero.
	mod.OnStart(func(args []string) {
		_ = console.CitadelTrooperSpawnEnabled.Set(false)
		_ = console.CitadelNeutralSpawnEnabled.Set(false)
		_ = console.CitadelAllowDuplicateHeroes.Set(true)
	})

	// Bring a fallen hero back after 3 seconds.
	mod.SetRespawnDelay(3 * time.Second)

	// Give each player who joins a hero on the smaller team, skipping the
	// game's team and hero screens, and welcome them. Hero: "haze" names the
	// hero and Team: 2 the team.
	mod.OnPlayerJoin(func(joined *mod.PlayerJoinedEvent) {
		connection := joined.GetConnection()
		player := mod.PlayerOf(connection.GetPlayer())
		player.Seat(mod.Seating{Hero: mod.AnyHero})
		_ = player.Announce({{name}}, "Welcome, "+connection.GetName()+".")
	})

	// Greet each player who types /hello in chat.
	mod.Command("hello", func(p mod.Player, args string) {
		_ = p.Chat({{greeting}})
	})
}

// main is required by Go and never runs; the server calls the handlers.
func main() {}
`

// luauMain is a new Luau mod's entry.
const luauMain = `local modlock = require("@modlock")
local console = require("@modlock/console")

-- Set the server up when the mod starts: no troopers in the lanes or creeps
-- in the jungle, and any number of players on the same hero.
modlock.onStart(function()
	console.apply({
		citadel_trooper_spawn_enabled = false,
		citadel_neutral_spawn_enabled = false,
		citadel_allow_duplicate_heroes = true,
	})
end)

-- Bring a fallen hero back after 3 seconds.
modlock.setRespawnDelay(3)

-- Give each player who joins a hero on the smaller team, skipping the game's
-- team and hero screens, and welcome them. hero = "haze" names the hero and
-- team = 2 the team.
modlock.onPlayerJoin(function(joined)
	local connection = joined.connection
	connection.player:seat({ hero = "any" })
	connection.player:announce({{name}}, "Welcome, " .. connection.name .. ".")
end)

-- Greet each player who types /hello in chat.
modlock.command("hello", function(player)
	player:chat({{greeting}})
end)
`

// luauConfig is a Luau project's .luaurc, which the analyzer and editors
// read: strict checking, and the @modlock alias for the installed library.
const luauConfig = `{
  "languageMode": "strict",
  "aliases": {
    "modlock": "./.modlock/modlock"
  }
}
`
