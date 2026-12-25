// Interfaces is the part of the renderer every host of mod interfaces needs:
// it draws each mod's tree and sends everything the player does with it back
// to the server. Presses, actions, edits, list windows and the overlay and
// placement reports each leave the game as a console command, and every one of
// them goes through the host's single command sink, so a host that draws mod
// interfaces cannot forget one kind of report while the others keep working.

import type { Overlay, Screen } from '../../src/wasm/ui/ui.pb.js'
import { actionCommand } from './wire/data.js'
import {
  Drawing,
  inputCommand,
  type Layouts,
  type Panel,
  type Panorama,
  pressCommand,
  windowCommand,
} from './draw.js'
import { readScreenHud } from './hud.js'
import { languageCommand, normalizeLanguage } from './language.js'
import type { MenuHost } from './draw/menu.js'
import { overlayCommand, OverlayFollow } from './overlay.js'
import { PlacementFollow } from './wire/placement.js'

/**
 * Command runs a console command line in the player's game, which the game
 * sends to the server. An empty line, which a refused name produces, is
 * skipped before it reaches the sink.
 */
export type Command = (line: string) => void

/** InterfacesHost is what a host gives the interfaces it draws. */
export interface InterfacesHost {
  /** panorama reaches the game; its Schedule paces the reports. */
  panorama: Panorama & {
    Schedule(seconds: number, callback: () => void): void
  }
  /** layer is the pass-through panel the interfaces draw in. */
  layer: Panel
  /**
   * overShop is a second such panel for the interfaces that ask to stay up
   * over the stock shop, for a host that hides layer under it. Without it,
   * every interface draws in layer.
   */
  overShop?: Panel
  /** command sends each line to the server. */
  command: Command
  /** overlay reads which stock overlay holds the player's input. */
  overlay: () => Overlay
  /** layouts loads the layouts of mods whose content the host reviewed. */
  layouts?: Layouts
  /** menuHost lets menus hold the cursor and the escape key. */
  menuHost?: MenuHost
  /** pressed runs as a press leaves, so the host can sound it. */
  pressed?: () => void
  /**
   * language returns the player's effective language tag or Steam language
   * name (override or $.Language()). When omitted, panorama.Language is read.
   */
  language?: () => string
}

/**
 * Interfaces draws the mods' interfaces and reports to each mod what its
 * screen asks for: the overlay to the mods that follow it, and where the
 * screen placed each root to the mods that follow placement.
 */
export class Interfaces {
  private readonly drawing: Drawing
  private readonly overlays: OverlayFollow
  private readonly placing: PlacementFollow
  private readonly send: Command
  private readonly readLanguage: () => string
  private lastLanguage = ''

  constructor(host: InterfacesHost) {
    // Every command leaves through the one sink.
    const send = (line: string) => {
      if (line) host.command(line)
    }
    this.send = send
    this.readLanguage =
      host.language ?? (() => host.panorama.Language?.() ?? '')
    const schedule = (seconds: number, callback: () => void) => {
      host.panorama.Schedule(seconds, callback)
    }
    this.drawing = new Drawing(
      host.panorama,
      host.layer,
      (mod, node, action) => {
        host.pressed?.()
        send(
          action === undefined
            ? pressCommand(mod, node)
            : actionCommand(mod, node, action, ''),
        )
      },
      host.layouts,
      (mod, node, value) => send(inputCommand(mod, node, value)),
      host.menuHost,
      (mod, node, first, count, focus) =>
        send(windowCommand(mod, node, first, count, focus)),
      host.overShop,
    )
    this.overlays = new OverlayFollow(
      host.overlay,
      (mod, overlay) => send(overlayCommand(mod, overlay)),
      schedule,
    )
    this.placing = new PlacementFollow(
      () => this.drawing.placement(),
      send,
      schedule,
    )
    this.syncLanguage()
  }

  /**
   * syncLanguage reports the player's normalized language to the game server
   * whenever it changes.
   */
  syncLanguage(): void {
    const tag = normalizeLanguage(this.readLanguage())
    if (!tag || tag === this.lastLanguage) return
    this.lastLanguage = tag
    this.send(languageCommand(tag))
  }

  /**
   * setLanguage reports an explicit language change to the game server right
   * away without waiting for the next draw.
   */
  setLanguage(raw: string): void {
    const tag = normalizeLanguage(raw)
    if (!tag || tag === this.lastLanguage) return
    this.lastLanguage = tag
    this.send(languageCommand(tag))
  }

  /**
   * draw draws screen, or clears the interfaces for null, and follows what
   * its roots ask. Placement is read after the draw, which made the boxes.
   */
  draw(screen: Screen | null): void {
    // Sync language if the host override changed, then draw and follow HUD state.
    this.syncLanguage()
    const hud = readScreenHud(screen)
    this.overlays.follow(hud.overlayMods)
    this.drawing.draw(screen)
    this.placing.follow(hud.placementMods)
  }

  /** scoreboard tells the menus the scoreboard key is held or let go. */
  scoreboard(pressed: boolean): void {
    this.drawing.scoreboard(pressed)
  }

  /**
   * release stops every report and lets go of what the drawing holds outside
   * its panels, as the player leaves the game.
   */
  release(): void {
    this.overlays.follow(new Set())
    this.placing.follow(new Map())
    this.drawing.release()
  }
}
