// Stock overlays, such as the chat, the shop and the escape menu, capture the
// player's input. OverlayReader names the one that holds it now, for the menus
// and actions that yield to it, and OverlayFollow reports it to each mod whose
// root asks.

import { Overlay } from '../../src/wasm/ui/ui.pb.js'
import { Agenda, type Schedule } from './agenda.js'
import type { MenuHost } from './menu.js'
import { childrenOf, type Panel, type PanelTree, topOf } from './panel.js'

export { writeOverlay as overlayCommand } from './gen/reports.js'

/**
 * CHAT_OPEN is the class the game keeps on its chat box while the player
 * types in it and reads its history.
 */
export const CHAT_OPEN = 'ChatExpanded'

/** CHAT_BOX is the id of the game's chat box, a CitadelChat, in its HUD. */
const CHAT_BOX = 'Chat'

/** followTick is how often the HUD is read while a mod follows it, in seconds. */
const followTick = 0.1

/**
 * findChatBox returns the game's chat box in the interface panel sits in, or
 * null where there is none.
 */
export function findChatBox(panel: Panel): Panel | null {
  const box = topOf(panel).FindChildTraverse(CHAT_BOX)
  return box?.paneltype === 'CitadelChat' ? box : null
}

/** stockOf is the overlay as the menus see it: the escape menu, another, or none. */
export function stockOf(overlay: Overlay): ReturnType<MenuHost['stock']> {
  if (overlay === Overlay.NONE) return null
  return overlay === Overlay.ESCAPE_MENU ? 'escape' : 'other'
}

/** OverlayPanel is what OverlayReader reads of the game's HUD panels. */
export interface OverlayPanel extends Pick<
  PanelTree<OverlayPanel>,
  | 'IsValid'
  | 'BHasClass'
  | 'FindChild'
  | 'FindChildTraverse'
  | 'GetChildCount'
  | 'GetChild'
> {
  BHasKeyFocus?(): boolean
}

/**
 * OverlayReader reads the game's HUD for the overlay that holds the player's
 * input. It keeps the chat box and the shop it found, since a follower reads
 * them every tick, and finds them again once the game replaces them.
 */
export class OverlayReader {
  private readonly found = new Map<string, OverlayPanel | null>()

  constructor(private readonly game: OverlayPanel) {}

  /** read names the first open overlay, in the order the Overlay enum gives. */
  read(): Overlay {
    // Chat holds the input while open or while its entry has focus.
    const { game } = this
    const chat = this.find(CHAT_BOX)
    if (
      chat?.BHasClass(CHAT_OPEN) ||
      chat?.FindChildTraverse('ChatInput')?.BHasKeyFocus?.()
    ) {
      return Overlay.CHAT
    }

    // The game marks its other overlays with a class.
    if (this.find('CitadelHudHeroShop')?.BHasClass('gShopOpen')) {
      return Overlay.SHOP
    }
    if (game.BHasClass('gEditingBuilds')) return Overlay.BUILDS
    if (game.BHasClass('gItemDraftOpen')) return Overlay.ITEM_DRAFT

    // A stock popup shows while its panel is not hidden.
    const popups = game.FindChild('PopupManager')
    const shown = (popups ? childrenOf(popups) : []).some(
      (popup) => popup.BHasClass('PopupPanel') && !popup.BHasClass('Hidden'),
    )
    if (shown) return Overlay.POPUP
    const escape = [game, game.FindChild('EscapeMenu')].some((panel) =>
      panel?.BHasClass('ShowEscapeMenu'),
    )
    return escape ? Overlay.ESCAPE_MENU : Overlay.NONE
  }

  /** find returns the panel with id, searching again once the game drops it. */
  private find(id: string): OverlayPanel | null {
    // The game keeps these panels until it rebuilds its HUD.
    const kept = this.found.get(id)
    if (kept?.IsValid()) return kept
    const panel = this.game.FindChildTraverse(id)
    this.found.set(id, panel)
    return panel
  }
}

/** Send reports overlay to mod. */
export type Send = (mod: string, overlay: Overlay) => void

/**
 * OverlayFollow reports the overlay to each following mod: the current one
 * when the mod starts to follow, then each change.
 */
export class OverlayFollow {
  private mods: ReadonlySet<string> = new Set()
  private last = Overlay.NONE
  private readonly agenda: Agenda

  constructor(
    private readonly read: () => Overlay,
    private readonly send: Send,
    schedule: Schedule,
  ) {
    this.agenda = new Agenda(schedule)
  }

  /** follow sets the mods whose roots follow overlays, as the screen asks. */
  follow(mods: ReadonlySet<string>): void {
    // A new follower hears the current overlay; the others hear only a change.
    const known = this.mods
    this.mods = mods
    this.report(known)
    if (mods.size === 0) return
    this.agenda.repeat('overlay', followTick, () => {
      if (this.mods.size !== 0) this.report(this.mods)
      return this.mods.size !== 0
    })
  }

  /** report sends the overlay to each mod that known lacks, or to all if it changed. */
  private report(known: ReadonlySet<string>): void {
    const now = this.read()
    for (const mod of this.mods) {
      if (!known.has(mod) || now !== this.last) this.send(mod, now)
    }
    this.last = now
  }
}
