// Hiding the whole HUD leaves the panels the player still needs: the chat, the
// menus and the interfaces drawn over the HUD. A panel hides everything in it,
// so the guard hides the panels beside the way down to each one that stays.

import { HIDDEN_MARK } from './hide.js'
import { children, type GuardPanel } from './panel.js'

/** Scope is what a finder knows beyond the game's HUD. */
export interface Scope {
  /** kept are panels HUD_PART_ALL leaves, beside those it knows by id. */
  readonly kept: readonly GuardPanel[]
  /**
   * restoring is a restore: it finds every panel a mark may stand on, not
   * only those to hide now.
   */
  readonly restoring: boolean
}

/**
 * KEPT_IDS are the ids of the game's panels HUD_PART_ALL leaves: its chat, the
 * history and text box Enter opens (Chat) and the top bar's bubbles
 * (Team1Chat, Team2Chat); and the menus the player opens with the layers that
 * draw them, as hud.xml lays them out: the escape menu with the party beside
 * it, the hero shop, popups, context menus, tooltips and the cover the game
 * fades in from. A menu the guard hid would still open and take the keys,
 * unseen, so Esc and Enter would seem to do nothing.
 */
const KEPT_IDS: ReadonlySet<string> = new Set([
  'Chat',
  'Team1Chat',
  'Team2Chat',
  'EscapeMenu',
  'CitadelPartyContainer',
  'CitadelHudHeroShop',
  'PopupManager',
  'ContextMenuManager',
  'TooltipManager',
  'LoadInFadeCover',
])

/**
 * KEPT_PREFIX matches the panels of interfaces drawn over the HUD, by Modlock
 * or by another host of its screens.
 */
const KEPT_PREFIX = /^(Modlock|Hyperline)/

/**
 * KEPT_PREFIX_DEPTH is how many levels below the HUD the panels of those
 * interfaces are looked for, without walking the whole HUD.
 */
const KEPT_PREFIX_DEPTH = 2

/**
 * KEPT_CLASS names the panel HUD_PART_ALL leaves that hud.xml gives no id:
 * the ping and chat wheels, which open while their key is held.
 */
const KEPT_CLASS = 'RadialsRoot'

/** WALK_LIMIT bounds the panels a walk of the whole HUD looks at. */
const WALK_LIMIT = 20000

/** isKept reports whether HUD_PART_ALL leaves the panel with id. */
function isKept(id: string): boolean {
  return KEPT_PREFIX.test(id) || KEPT_IDS.has(id)
}

/**
 * everything returns the game's HUD panels beside the way down to the panels
 * that stay: those the guard knows and those in kept. Hiding them hides the
 * whole HUD but those. A restore also takes each marked panel, so a panel now
 * on the way, or one an earlier guard hid, comes back too.
 */
export function everything(
  hud: GuardPanel,
  { kept, restoring }: Scope,
): GuardPanel[] {
  // A live hide looks up the panels that stay, while a restore walks the
  // whole HUD to lift every mark left anywhere.
  const stays = (panel: GuardPanel) =>
    isKept(panel.id) || panel.BHasClass(KEPT_CLASS) || kept.includes(panel)
  const { found, marked } = restoring
    ? walkAll(hud, stays)
    : { found: findKept(hud), marked: [] }

  // Mark the way down to each, then take every panel beside it.
  const way = new Set<GuardPanel>()
  for (const panel of [...kept, ...found]) {
    let at: GuardPanel | null = panel
    for (; at && at !== hud; at = at.GetParent()) way.add(at)
  }
  const parts: GuardPanel[] = []
  const walk = (parent: GuardPanel) => {
    for (const child of children(parent)) {
      if (stays(child)) continue
      if (way.has(child)) walk(child)
      else parts.push(child)
    }
  }
  walk(hud)
  return [...parts, ...marked]
}

/**
 * findKept finds the panels under hud that the guard knows to stay without
 * walking the whole HUD: the game looks up those with an id or a class, and
 * interface panels sit in the HUD's first levels.
 */
function findKept(hud: GuardPanel): GuardPanel[] {
  // Look up the game's own panels.
  const found: GuardPanel[] = []
  for (const id of KEPT_IDS) {
    const panel = hud.FindChildTraverse(id)
    if (panel) found.push(panel)
  }
  found.push(...hud.FindChildrenWithClassTraverse(KEPT_CLASS))

  // Scan the first levels for interface panels.
  const scan = (parent: GuardPanel, depth: number) => {
    for (const child of children(parent)) {
      if (KEPT_PREFIX.test(child.id)) found.push(child)
      else if (depth > 1 && !isKept(child.id)) scan(child, depth - 1)
    }
  }
  scan(hud, KEPT_PREFIX_DEPTH)
  return found
}

/**
 * walkAll walks the whole HUD level by level, and returns the panels that
 * stay, without looking inside them, and every panel a guard marked.
 */
function walkAll(
  hud: GuardPanel,
  stays: (panel: GuardPanel) => boolean,
): { found: GuardPanel[]; marked: GuardPanel[] } {
  // The queue holds the panels whose children are still to be looked at.
  const found: GuardPanel[] = []
  const marked: GuardPanel[] = []
  const queue = [hud]
  for (let next = 0; next < queue.length && next < WALK_LIMIT; next++) {
    for (const child of children(queue[next]!)) {
      if (stays(child)) found.push(child)
      else queue.push(child)
      if (child.GetAttributeString(HIDDEN_MARK, '') !== '') marked.push(child)
    }
  }
  return { found, marked }
}
