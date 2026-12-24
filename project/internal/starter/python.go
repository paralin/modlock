package starter

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// pythonMain is a new Python mod's entry.
const pythonMain = `import modlock
from modlock import console


# Set the server up when the mod starts: no troopers in the lanes or creeps
# in the jungle, and any number of players on the same hero.
@modlock.on_start
def start(args: list[str]) -> None:
    console.apply(
        {
            "citadel_trooper_spawn_enabled": False,
            "citadel_neutral_spawn_enabled": False,
            "citadel_allow_duplicate_heroes": True,
        }
    )


# Bring a fallen hero back after 3 seconds.
modlock.set_respawn_delay(3)


# Give each player who joins a hero on the smaller team, skipping the game's
# team and hero screens, and welcome them. hero="haze" names the hero and
# team=2 the team.
@modlock.on_player_join
def joined(event: modlock.PlayerJoinedEvent) -> None:
    connection = event.connection
    connection.player.seat(hero="any")
    connection.player.announce({{name}}, f"Welcome, {connection.name}.")


# Greet each player who types /hello in chat.
@modlock.command("hello")
def hello(player: modlock.Player, args: str) -> None:
    player.chat({{greeting}})
`

// pythonConfig is a Python project's pyrightconfig.json, which the checker
// and editors read: standard checking against the runtime's Python, with the
// installed library on the import path. A value that may be None and a
// parameter without an annotation are warnings, which the build prints and
// passes, since a mod often knows the value is there.
const pythonConfig = `{
  "typeCheckingMode": "standard",
  "pythonVersion": "3.14",
  "extraPaths": [".modlock"],
  "reportMissingModuleSource": false,
  "reportMissingParameterType": "warning",
  "reportOptionalMemberAccess": "warning",
  "reportOptionalSubscript": "warning",
  "reportOptionalIterable": "warning",
  "reportOptionalCall": "warning",
  "reportOptionalOperand": "warning",
  "reportOptionalContextManager": "warning",
  "exclude": ["build", ".modlock"]
}
`

// pythonConfigsBefore are the configurations earlier versions wrote. A
// project that still has one unchanged gets the current one on its next
// build; one its author edited is left alone.
var pythonConfigsBefore = []string{
	`{
  "typeCheckingMode": "strict",
  "pythonVersion": "3.14",
  "extraPaths": [".modlock"],
  "reportMissingModuleSource": false,
  "exclude": ["build", ".modlock"]
}
`,
	`{
  "typeCheckingMode": "strict",
  "pythonVersion": "3.14",
  "extraPaths": [".modlock"],
  "reportMissingModuleSource": false,
  "reportUnknownParameterType": false,
  "reportUnknownMemberType": false,
  "reportUnknownArgumentType": false,
  "reportUnknownVariableType": false,
  "exclude": ["build", ".modlock"]
}
`,
}

// RefreshPythonConfig replaces a configuration an earlier version wrote, if
// the project still has it unchanged.
func RefreshPythonConfig(dir string) error {
	// Leave a missing or edited configuration alone.
	file := filepath.Join(dir, "pyrightconfig.json")
	data, err := os.ReadFile(file)
	if err != nil || !slices.Contains(pythonConfigsBefore, strings.ReplaceAll(string(data), "\r\n", "\n")) {
		return nil
	}
	return os.WriteFile(file, []byte(pythonConfig), 0o644)
}
