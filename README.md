<p align="center">
  <img src=".github/assets/hyperline-mark.svg" alt="Hyperline" width="112">
</p>

<h1 align="center">Hyperline Modlock</h1>

<p align="center">
  <strong>Custom game modes for Deadlock, in a language you already know.</strong><br>
  TypeScript, JavaScript, Luau, Python or Go, sandboxed on the game server.
</p>

<p align="center">
  <a href="#getting-started">Install</a> ·
  <a href="https://docs.hyperline.gg/">Documentation</a> ·
  <a href="examples">Examples</a> ·
  <a href="https://discord.gg/DCErWrCFvh">Discord</a> ·
  <a href="https://hyperline.gg">hyperline.gg</a>
</p>

---

Build custom game modes for [Deadlock] in TypeScript, JavaScript, Luau, Python
or Go. **Modlock** runs your code on the game server in a WebAssembly sandbox.
All five languages use the same events and game calls, defined in a shared
Protobuf schema. When you're ready to share your mod, `modlock publish`
uploads it to [hyperline.gg].

[Deadlock]: https://store.steampowered.com/app/1422450/Deadlock/
[hyperline.gg]: https://hyperline.gg

Here's a TypeScript mod that replies when a player types `/hello` in chat.

```ts
import { command } from 'modlock'

command('hello', (player) => {
  player.chat('Hello from TypeScript!')
})
```

> **Modlock is in early development.** APIs may change without notice between
> releases.

| Language               | Guide                                                        | Example                                           |
| ---------------------- | ------------------------------------------------------------ | ------------------------------------------------- |
| TypeScript, JavaScript | [TypeScript](https://docs.hyperline.gg/languages/typescript) | [`arena`](examples/arena)                         |
| Luau                   | [Luau](https://docs.hyperline.gg/languages/luau)             | [`bounty`](examples/bounty)                       |
| Python                 | [Python](https://docs.hyperline.gg/languages/python)         | [`hero-build-python`](examples/hero-build-python) |
| Go                     | [Go](https://docs.hyperline.gg/languages/go)                 | [`race`](examples/race)                           |

## Getting started

Install the `modlock` command using one of the options below. If you're
writing a Go mod, install [Go](https://go.dev/dl/) too. The other languages
need no separate toolchain.

Windows, in PowerShell:

```powershell
irm https://raw.githubusercontent.com/paralin/modlock/master/install.ps1 | iex
```

macOS or Linux, in a terminal:

```sh
curl -fsSL https://raw.githubusercontent.com/paralin/modlock/master/install.sh | sh
```

If you use npm, you can install Modlock as a development dependency on any of
these platforms.

```sh
npm install --save-dev @modlock/modlock
```

With a local npm install, prefix each Modlock command with `npx`, as in
`npx modlock new`. For manual downloads or help with your `PATH`, see
[Install](https://docs.hyperline.gg/start/install).

### Run your first mod

The first command asks for a name and language. Name the project `my-mod` to
follow along, or use the directory Modlock creates in the `cd` command.

```sh
modlock new
cd my-mod
modlock dev
```

`modlock dev` builds your mod, starts a local server and launches Deadlock
through Steam. Type `/hello` in chat, change the reply in your editor and save.
Type `/hello` again to see your change without restarting the game. On a
computer without Deadlock, you can try the command in the terminal instead.

[Your first mod](https://docs.hyperline.gg/start/first-mod) explains
the generated files and how live reload works. For a complete game mode, try
[`arena`](examples/arena) in TypeScript, [`bounty`](examples/bounty) in Luau or
[`race`](examples/race) in Go. You'll find more in [`examples`](examples).

## Agent quickstart

Coding assistants and scripts can drive Modlock with the CLI alone. In scripts
and with `--json`, `modlock new` with a directory, `--language` and `--name`
asks no questions. Add `--json` for one JSON event per line on standard
output.

```sh
modlock new my-mod --language typescript --name "My Mod"
cd my-mod
modlock --json build
modlock --json dev --sandbox --watch=false
modlock daemon stop
```

`modlock --json build` reports `building` and `built` events such as
`{"built":{"dir":"...","ok":true}}`. `modlock --json dev --sandbox
--watch=false` builds once and runs the mod in the sandbox without Deadlock or
a Hyperline sign-in, emitting `sandbox`, `host.ready` and `host.started`
events. With `--json`, each line of standard input is a `cli.Input` as JSON,
and `dev` ends when standard input closes. A command exits `0` on success and
non-zero on failure, with errors on standard error.

Local development and the sandbox need no account; `modlock login` is for
publishing and multiplayer (`publish`, `join`, `play --host` and
`play --lobby`). On Windows, open a new terminal after installing so `modlock`
is on `PATH`, or call `$env:LOCALAPPDATA\Programs\modlock\modlock.exe` from
scripts. `modlock daemon stop` stops the background daemon; `modlock daemon
status` starts it again if it is not running.

MCP-capable clients can use `modlock mcp --http 127.0.0.1:7778` as an optional
adapter. CLI commands with `--json` are the primary path for agents. See
[Agent quickstart](https://docs.hyperline.gg/start/agent) for the event
stream and details.

## Documentation

Choose a language in the [documentation](https://docs.hyperline.gg/).
The site remembers your choice as you move between pages and shows samples in
that language where available.

| Section                                                     | What you'll find                                                  |
| ----------------------------------------------------------- | ----------------------------------------------------------------- |
| [Start](https://docs.hyperline.gg/start/install)            | Install Modlock and build your first game mode.                   |
| [Languages](https://docs.hyperline.gg/languages/typescript) | Set up your editor and use each language's library.               |
| [Guides](https://docs.hyperline.gg/guides/events)           | Handle events, manage players, schedule timers and place objects. |
| [Patterns](https://docs.hyperline.gg/patterns)              | Adapt recipes for commands, inputs, scoring, races and rotations. |
| [Reference](https://docs.hyperline.gg/reference/cli)        | Look up commands, manifest fields and publishing options.         |
| [Internals](https://docs.hyperline.gg/internals/protocol)   | Explore the protocol, build from source or write a native plugin. |

The site's source is in [`docs`](docs). To serve the site locally, run
`bun install` and `bun run dev` there.

## Why WebAssembly

[Wasmtime] compiles each mod to machine code with Cranelift. The server calls
your mod during a game frame and waits for its response. That gives your code
time to handle a command or change the outcome of a hit in the same frame.

The sandbox limits each mod to the calls in the schema. A mod can read and
write its own files, but it has no network access and cannot read environment
variables. If a mod crashes, loops forever or exceeds its memory limit, the
server stops it, logs the reason and keeps the match running. A slow handler
can still finish within the time limit. Players see a warning in chat and
anyone can restart a slow or stopped mod with `/restartmod`.

You can add support for another language that compiles to WebAssembly by
writing a small library for the game calls. The server looks up fields and
inputs by name, so a change to their memory offsets in a game update doesn't
require you to rebuild your mod.

[Wasmtime]: https://wasmtime.dev

## Acknowledgments

Thanks to the Deadlock modding community, whose research made this possible. See
[ATTRIBUTION.md](ATTRIBUTION.md).

## License

MIT. See [LICENSE](LICENSE).

---

<p align="center">
  Questions, ideas or a mod to show off? Join us on
  <a href="https://discord.gg/DCErWrCFvh">Discord</a>.
</p>
