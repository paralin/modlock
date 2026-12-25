// Interfaces is the part of the renderer every host of mod interfaces needs:
// it draws each mod's tree and sends everything the player does with it back
// to the server. Presses, actions, edits, list windows and the overlay and
// placement reports each leave the game as a console command, and every one of
// them goes through the host's single command sink, so a host that draws mod
// interfaces cannot forget one kind of report while the others keep working.

import type { Overlay, Screen } from '../../src/wasm/ui/ui.pb.js'
import {
  createDrawing,
  type Drawing,
  type DrawingReport,
  type Layouts,
  type Panel,
  type Panorama,
} from './draw.js'
import {
  writeAction,
  writeInput,
  writeOverlay,
  writePress,
  writeWindow,
} from './gen/reports.js'
import { readScreenHud } from './hud.js'
import { languageCommand, normalizeLanguage } from './language.js'
import type { MenuHost } from './menu.js'
import { OverlayFollow } from './overlay.js'
import { PlacementFollow } from './placement.js'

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
    this.drawing = createDrawing(
      host.panorama,
      host.layer,
      (report) => {
        if (report.case === 'press' || report.case === 'action') {
          host.pressed?.()
        }
        send(lineOf(report))
      },
      host.layouts,
      host.menuHost,
      host.overShop,
    )
    this.overlays = new OverlayFollow(
      host.overlay,
      (mod, overlay) => send(writeOverlay(mod, overlay)),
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
    this.setLanguage(this.readLanguage())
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

/** lineOf returns the console command that carries report to the server. */
function lineOf(report: DrawingReport): string {
  switch (report.case) {
    case 'press':
      return writePress(report.value.mod, report.value.node)
    case 'action': {
      const { mod, node, action, payload } = report.value
      return writeAction(mod, node, action, payload)
    }
    case 'input': {
      const { mod, node, value } = report.value
      return writeInput(mod, node, value)
    }
    case 'window': {
      const { mod, node, first, count, focus } = report.value
      return writeWindow(mod, node, first, count, focus)
    }
  }
}
