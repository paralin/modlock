package starter

import (
	"strings"

	"github.com/paralin/modlock/src/wasm"
)

// scriptMain is a new TypeScript or JavaScript mod's entry.
const scriptMain = `import { command, onPlayerJoin, onStart, setRespawnDelay } from 'modlock'
import { apply } from 'modlock/console'

// Set the server up when the mod starts: no troopers in the lanes or creeps
// in the jungle, and any number of players on the same hero.
onStart(() => {
  apply({
    citadel_trooper_spawn_enabled: false,
    citadel_neutral_spawn_enabled: false,
    citadel_allow_duplicate_heroes: true,
  })
})

// Bring a fallen hero back after 3 seconds.
setRespawnDelay(3)

// Give each player who joins a hero on the smaller team, skipping the game's
// team and hero screens, and welcome them. hero: 'haze' names the hero and
// team: 2 the team.
onPlayerJoin(({ connection }) => {
  connection.player.seat({ hero: 'any' })
  connection.player.announce({{name}}, 'Welcome, ' + connection.name + '.')
})

// Greet each player who types /hello in chat.
command('hello', (player) => {
  player.chat({{greeting}})
})
`

// scriptConfig is a new script mod's tsconfig.json, which the build's type
// check and editors read. {{scripts}} enables checking JavaScript.
const scriptConfig = `{
  "compilerOptions": {
    "target": "es2023",
    "module": "esnext",
    "moduleResolution": "bundler",
    "lib": ["es2023"],
    "types": [],{{scripts}}
    "jsx": "react-jsx",
    "jsxImportSource": "modlock",
    "strict": true,
    "noEmit": true
  },
  "exclude": ["build", "node_modules"]
}
`

// ScriptConfig returns the tsconfig.json of a script mod in language, which
// checks JavaScript sources too when the mod is written in JavaScript.
func ScriptConfig(language wasm.Manifest_Language) string {
	scripts := ""
	if language == wasm.Manifest_LANGUAGE_JAVASCRIPT {
		scripts = "\n    \"allowJs\": true,\n    \"checkJs\": true,"
	}
	return strings.ReplaceAll(scriptConfig, "{{scripts}}", scripts)
}

// ScriptMain returns the source entry of a TypeScript or JavaScript mod.
func ScriptMain(language wasm.Manifest_Language) string {
	if language == wasm.Manifest_LANGUAGE_JAVASCRIPT {
		return "main.js"
	}
	return "main.ts"
}
