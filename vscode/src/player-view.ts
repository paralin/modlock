import * as vscode from 'vscode'

import type { JsonValue } from '@aptre/protobuf-es-lite'
import type { InputValue } from '../../panorama/src/draw.js'
import { Screen } from '../../src/wasm/ui/ui.pb.js'

import { page } from './player-view/page.js'
import type { Line, Session } from './session.js'

/** Shown is what the page draws: one player's screen and transcript. */
export interface Shown {
  /** running is true while a session runs. */
  running: boolean
  /** sandbox is true when the player is the sandbox's stand-in. */
  sandbox: boolean
  /** player names whose view it is, empty when no player has joined. */
  player: string
  /** screen is the player's Screen as protobuf JSON. */
  screen: JsonValue
  /** lines are the player's latest messages and commands. */
  lines: Line[]
}

/** Asked is what the page asks the extension to do. */
export type Asked =
  | { type: 'ready' }
  | { type: 'run' }
  | { type: 'command'; line: string }
  | { type: 'press'; mod: string; node: string }
  | { type: 'change'; mod: string; node: string; value: InputValue }
  | {
      type: 'window'
      mod: string
      node: string
      first: number
      count: number
      focus: string
    }

/** Player acts as the stand-in player in the sandbox. */
export interface Player {
  /** command sends line as a command the player typed. */
  command(line: string): void
  /** press presses node in the interface mod shows the player in slot. */
  press(slot: number, mod: string, node: string): void
  /** change sets node, an input mod shows the player in slot, to value. */
  change(slot: number, mod: string, node: string, value: InputValue): void
  /**
   * window asks for count rows of a list node from first, for slot, and
   * names the focused row's key, or "" for none.
   */
  window(
    slot: number,
    mod: string,
    node: string,
    first: number,
    count: number,
    focus: string,
  ): void
}

/**
 * PlayerView shows what one player sees in a webview: each mod's interface,
 * drawn by Modlock's own renderer over the page's DOM, and the messages mods
 * show them. It follows the chosen player, or the first player in the
 * session. In the sandbox the person plays the stand-in player from it,
 * pressing buttons, editing inputs and typing commands.
 */
export class PlayerView {
  private panel: vscode.WebviewPanel | undefined
  /** slot is the chosen player's slot; undefined follows the first player. */
  private slot: number | undefined

  constructor(
    private readonly extension: vscode.Uri,
    private readonly session: Session,
    private readonly player: Player,
  ) {
    session.onDidChange(() => this.post())
    session.onDidChangeSeen((slot) => {
      if (slot === this.shown()) {
        this.post()
      }
    })
  }

  /** show opens the view on the player in slot, or the first player. */
  show(slot?: number): void {
    // Reveal an open panel on the asked-for player.
    this.slot = slot
    if (this.panel) {
      this.panel.reveal(undefined, true)
      this.post()
      return
    }

    // Open the page; it asks for the view once it has loaded.
    const dist = vscode.Uri.joinPath(this.extension, 'dist')
    this.panel = vscode.window.createWebviewPanel(
      'modlock.playerView',
      'Player View',
      { viewColumn: vscode.ViewColumn.Beside, preserveFocus: true },
      { enableScripts: true, localResourceRoots: [dist] },
    )
    this.panel.iconPath = vscode.Uri.joinPath(
      this.extension,
      'media',
      'modlock.svg',
    )
    this.panel.webview.html = page(
      this.panel.webview,
      vscode.Uri.joinPath(dist, 'player-view.js'),
    )
    this.panel.webview.onDidReceiveMessage((asked: Asked) => this.act(asked))
    this.panel.onDidDispose(() => {
      this.panel = undefined
    })
  }

  /** act does what the page asked. */
  private act(asked: Asked): void {
    const slot = this.shown()
    switch (asked.type) {
      case 'ready':
        this.post()
        break
      case 'run':
        void vscode.commands.executeCommand('modlock.run')
        break
      case 'command':
        this.player.command(asked.line)
        break
      case 'press':
        if (slot !== undefined) {
          this.player.press(slot, asked.mod, asked.node)
        }
        break
      case 'change':
        if (slot !== undefined) {
          this.player.change(slot, asked.mod, asked.node, asked.value)
        }
        break
      case 'window':
        if (slot !== undefined) {
          const { mod, node, first, count, focus } = asked
          this.player.window(slot, mod, node, first, count, focus)
        }
        break
    }
  }

  /** shown returns the slot of the player the view draws. */
  private shown(): number | undefined {
    if (this.slot !== undefined && this.session.players.has(this.slot)) {
      return this.slot
    }
    return [...this.session.players.keys()].sort((a, b) => a - b)[0]
  }

  /** post sends the shown player's view to the page. */
  private post(): void {
    // Send the shown player's screen and transcript to an open panel.
    if (!this.panel) {
      return
    }
    const slot = this.shown()
    const player =
      slot === undefined ? undefined : this.session.players.get(slot)
    const name = player ? player.name || `Player ${player.slot}` : ''
    const shown: Shown = {
      running: this.session.running,
      sandbox: this.session.sandbox !== '',
      player: name,
      screen: Screen.toJson(
        slot === undefined ? {} : this.session.screen(slot),
      ),
      lines: slot === undefined ? [] : this.session.transcript(slot),
    }
    this.panel.title = name ? `Player View: ${name}` : 'Player View'
    void this.panel.webview.postMessage(shown)
  }
}
