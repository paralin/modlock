<div align="center">

<h1>Modlock</h1>

<p><b>Custom game modes for Deadlock, in a language you already know.</b></p>

<a href="https://discord.gg/DCErWrCFvh"><img alt="Join the Discord" src="https://img.shields.io/badge/Join_the_Discord-5865F2?style=for-the-badge&logo=discord&logoColor=white"></a>
<a href="#getting-started"><img alt="Install" src="https://img.shields.io/badge/Install-2b2b2b?style=for-the-badge&logo=github&logoColor=white"></a>
<a href="https://hyperline.gg"><img alt="Publish on hyperline.gg" src="https://img.shields.io/badge/Publish_on-hyperline.gg-e4572e?style=for-the-badge"></a>

<p>
<img alt="TypeScript" src="https://img.shields.io/badge/TypeScript-3178C6?style=flat-square&logo=typescript&logoColor=white">
<img alt="JavaScript" src="https://img.shields.io/badge/JavaScript-F7DF1E?style=flat-square&logo=javascript&logoColor=black">
<img alt="Luau" src="https://img.shields.io/badge/Luau-00A2FF?style=flat-square&logo=lua&logoColor=white">
<img alt="Python" src="https://img.shields.io/badge/Python-3776AB?style=flat-square&logo=python&logoColor=white">
<img alt="Go" src="https://img.shields.io/badge/Go-00ADD8?style=flat-square&logo=go&logoColor=white">
<img alt="License: MIT" src="https://img.shields.io/badge/License-MIT-green?style=flat-square">
</p>

</div>

Build custom game modes for [Deadlock] in TypeScript, JavaScript, Luau, Python
or Go. **Modlock** runs your code on the game server in a WebAssembly sandbox.
All five languages use the same events and game calls, defined in a shared
Protobuf schema. When you're ready to share your mod, `modlock publish`
uploads it to [hyperline.gg] by default.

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
> releases. You can already build, run and publish mods in
> [TypeScript, JavaScript](https://paralin.github.io/modlock/languages/typescript),
> [Luau](https://paralin.github.io/modlock/languages/luau),
> [Python](https://paralin.github.io/modlock/languages/python) and
> [Go](https://paralin.github.io/modlock/languages/go).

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
[Install](https://paralin.github.io/modlock/start/install).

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

[Your first mod](https://paralin.github.io/modlock/start/first-mod) explains
the generated files and how live reload works. For a complete game mode, try
[`arena`](examples/arena) in TypeScript, [`bounty`](examples/bounty) in Luau or
[`race`](examples/race) in Go. You'll find more in [`examples`](examples).

## Documentation

Choose a language in the [documentation](https://paralin.github.io/modlock/).
The site remembers your choice as you move between pages and shows samples in
that language where available.

| Section                                                             | What you'll find                                                          |
| ------------------------------------------------------------------- | ------------------------------------------------------------------------- |
| [Start](https://paralin.github.io/modlock/start/install)            | Install Modlock and build your first game mode.                           |
| [Languages](https://paralin.github.io/modlock/languages/typescript) | Set up your editor and use each language's library.                       |
| [Guides](https://paralin.github.io/modlock/guides/events)           | Handle events, manage players, schedule timers and place objects.         |
| [Mechanics](https://paralin.github.io/modlock/mechanics/ready-up)   | Adapt a countdown, a scoring system or a race for your own mode.          |
| [Reference](https://paralin.github.io/modlock/reference/cli)        | Look up commands, manifest fields and publishing options.                 |
| [Internals](https://paralin.github.io/modlock/internals/protocol)   | Explore the protocol, build from source or write a native plugin.         |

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

<div align="center">

<b>Questions, ideas or a mod to show off?</b>

<a href="https://discord.gg/DCErWrCFvh"><img alt="Join the Discord" src="https://img.shields.io/badge/Join_the_Discord-5865F2?style=for-the-badge&logo=discord&logoColor=white"></a>

</div>
