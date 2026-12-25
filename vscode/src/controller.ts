import * as vscode from 'vscode'

import type { Event } from '../../cli/cli.pb.js'

import { offerInvite } from './invite.js'
import { Modlock } from './modlock.js'
import { PlayerView } from './player-view/view.js'
import { pickProject } from './project.js'
import { Report } from './report.js'
import { type Listener, Run } from './run.js'
import { Session } from './session.js'
import { Updates } from './updates.js'

/**
 * Controller runs the modlock command line for the commands and shows what it
 * reports in the views. One dev session runs at a time, in a Deadlock server
 * or in the sandbox.
 */
export class Controller {
  /** report shows what modlock prints and finds. */
  readonly report: Report
  /** session follows the running session's events. */
  readonly session: Session
  /** playerView shows what a player sees, and types and presses for them. */
  readonly playerView: PlayerView
  /** lastCommand is the line last typed as the stand-in player. */
  lastCommand = ''

  /** modlock finds the command line to run. */
  private readonly modlock: Modlock
  /** updates keeps the command line on the newest release. */
  private readonly updates: Updates
  /** running is the dev session, while one runs. */
  private running: Run | undefined
  /** listener takes the events and lines of every command. */
  private readonly listener: Listener = {
    event: (event) => this.event(event),
    text: (line) => this.report.text(line),
  }

  constructor(context: vscode.ExtensionContext) {
    // Make the parts the commands report to.
    this.modlock = new Modlock(context)
    this.report = new Report()
    this.session = new Session()

    // Route the Player View's typed lines, presses and edits to the running
    // session.
    this.playerView = new PlayerView(context.extensionUri, this.session, {
      command: (line) => this.say(line),
      press: (slot, mod, node) =>
        this.running?.send({
          body: { case: 'press', value: { mod, slot, node } },
        }),
      change: (slot, mod, node, value) =>
        this.running?.send({
          body: {
            case: 'change',
            value: { mod, event: { player: slot, node, value } },
          },
        }),
      window: (slot, mod, node, first, count, focus) =>
        this.running?.send({
          body: {
            case: 'window',
            value: { mod, event: { player: slot, node, first, count, focus } },
          },
        }),
    })

    // Take each newer release the command line reports.
    this.updates = new Updates(this.modlock, (args, cwd) => this.run(args, cwd))
  }

  /** setUp finds the command line now, so the first run does not wait for it. */
  setUp(): void {
    this.modlock
      .path()
      .catch((error: unknown) =>
        this.report.text(
          `Could not set up the modlock command line: ${String(error)}`,
        ),
      )
  }

  /** say types line as the stand-in player, the sandbox's only player. */
  say(line: string): void {
    // Only a running session has a player.
    if (!this.running) {
      return
    }

    // Show the line as theirs, and send it.
    this.lastCommand = line
    this.session.said([...this.session.players.keys()][0] ?? 0, line)
    this.report.text(`Player: ${line}`)
    this.running.send({ body: { case: 'command', value: line } })
  }

  /** run runs modlock with args in cwd to its end and returns its exit code. */
  async run(args: string[], cwd: string): Promise<number> {
    const started = new Run(await this.modlock.path(), args, cwd, this.listener)
    return started.done
  }

  /**
   * play runs the project the creator picks as the dev session, in place of a
   * running one, until it ends. args are modlock's, such as play --lobby to
   * let friends join.
   */
  async play(args: string[]): Promise<void> {
    // Stop the running session first.
    const project = await pickProject()
    if (!project) {
      return
    }
    if (this.running) {
      this.running.stop()
      await this.running.done
    }

    // Start the new one and follow it until it ends.
    const started = new Run(
      await this.modlock.path(),
      args,
      project.dir,
      this.listener,
    )
    this.running = started
    this.session.start()
    setContext('modlock.running', true)
    setContext('modlock.sandbox', false)
    this.report.showOutput(true)
    const code = await started.done
    if (this.running !== started) {
      return
    }

    // Return the views to idle, and report an exit with an error.
    this.running = undefined
    this.session.clear()
    this.report.idle()
    setContext('modlock.running', false)
    setContext('modlock.sandbox', false)
    if (code !== 0) {
      void vscode.window.showErrorMessage(
        'The Modlock session stopped with an error; see the Modlock output.',
      )
    }
  }

  /** stop ends the running session. */
  stop(): void {
    this.running?.stop()
  }

  /** event shows one event of the command line in every view it changes. */
  private event(event: Event): void {
    // A new invite is offered before the session replaces the old one.
    const body = event.body
    this.report.event(event)
    if (body?.case === 'hosting') {
      offerInvite(this.session.hosting, body.value)
    }
    this.session.event(event)

    // Without the game, the Player View is where the person plays.
    if (body?.case === 'sandbox') {
      setContext('modlock.sandbox', true)
      this.playerView.show()
    }

    // Take a newer release.
    if (body?.case === 'update') {
      this.updates.follow(body.value).catch(showError)
    }
  }
}

/** showError tells the creator why something they asked for failed. */
export function showError(error: unknown): void {
  void vscode.window.showErrorMessage(
    error instanceof Error ? error.message : String(error),
  )
}

/** setContext sets a context key the manifest's when clauses read. */
export function setContext(key: string, value: boolean): void {
  void vscode.commands.executeCommand('setContext', key, value)
}
