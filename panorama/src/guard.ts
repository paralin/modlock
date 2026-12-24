// The game's HUD panels persist from game to game, so a part a screen hides
// stays hidden in every later game, ranked matches included, unless something
// shows it again. The stock guard is the one writer of those panels. It
// reconciles on a level rather than on events: every tick it hides what the
// live screen claims while it is allowed to, and shows again everything its
// marks record otherwise, so a lost event, a reloaded script or a server that
// just goes away is undone by the next tick. Its states and the rules they
// keep are in ../StockGuard.tla.

import { type AbilityRow, HudPart } from '../../src/wasm/ui/ui.pb.js'
import { type AbilityHost, AbilityHud } from './ability-hud.js'
import { Agenda, Kept } from './agenda.js'
import type { GuardPanel } from './panel.js'
import { finders, HIDDEN_MARK, isNamedPart, type Scope } from './places.js'
import { clearVisibility } from './visibility.js'

export { BAR_GATE, BAR_MARK, SAME_CLICK_SECONDS } from './ability-hud.js'
export type { GuardPanel } from './panel.js'
export { type Finder, finders, HIDDEN_MARK, type Scope } from './places.js'

/** GuardHost is the guard's clock, and what its ability bar and display reach. */
export interface GuardHost extends AbilityHost {
  /** Schedule runs callback once after seconds, as $.Schedule does. */
  Schedule(seconds: number, callback: () => void): void
}

/** TICK_SECONDS is the tick while anything is hidden. */
export const TICK_SECONDS = 0.1

/**
 * WALK_SECONDS is how long the whole HUD's panels are kept between walks: a
 * walk reaches thousands of panels, too many for each tick, so the tick
 * checks the kept ones with IsValid and walks again when one is gone or the
 * kept ones are this old.
 */
export const WALK_SECONDS = 1

/**
 * LEASE_SECONDS is how long the last title keeps the guard allowed: the relay
 * sends a status title every 5 s while the server lists the player, so a
 * longer silence means the stream or the server is gone.
 */
export const LEASE_SECONDS = 30

/**
 * CONNECTED_TO_HIDEOUT is the class the game keeps on its HUD while the
 * client's server is the hideout, which it adds and drops with no event.
 */
export const CONNECTED_TO_HIDEOUT = 'connectedToHideout'

/**
 * COLLAPSE is the inline visibility the guard hides a panel with.
 *
 * A panel draws by its inline style.visibility when one is set, and otherwise
 * by its style sheets under the classes on its ancestors. Script's visible
 * reads the drawn value and writes the inline one: false writes "collapse",
 * true writes "visible", and either outlives every later class change and
 * the script that wrote it, so a guard that wrote visible true kept a
 * reminder the game shows by class drawn in every later game. The guard
 * writes only the inline value, and hands a panel back to its sheets with
 * clearVisibility, since null alone leaves a panel whose sheets name no
 * visibility collapsed.
 *
 * The game shows a named part's panels by class alone and writes no inline
 * value on them, so any it carries is a script's, such as a mod's own
 * visible write, and the guard's restore clears it. The game hides some
 * other panels the whole HUD's walk reaches by an inline collapse, so there
 * the guard gives back the value it replaced. The rules are in
 * ../StockPanel.tla.
 */
const COLLAPSE = 'collapse'

/** SHEETS is the mark on a panel the guard gives back to its sheets. */
const SHEETS = 'sheets'

/** recorded is the inline value a mark records the guard's collapse replaced. */
function recorded(mark: string): string | null {
  return mark === 'visible' || mark === COLLAPSE ? mark : null
}

/**
 * hidePanel hides one panel by an inline collapse. A panel drawn by sheets,
 * one a named part claims, is marked to go back to them. Any other is marked
 * with the inline value the collapse replaced, and a value another writer
 * set since the last tick is recorded in place of the older one, since it is
 * that writer's latest.
 */
export function hidePanel(panel: GuardPanel, sheets = false): void {
  // The guard's own collapse under a mark keeps its mark; any other value
  // is recorded, unless the panel goes back to its sheets, then covered.
  const inline = panel.style.visibility ?? null
  const mark = panel.GetAttributeString(HIDDEN_MARK, '')
  const next =
    sheets || mark === SHEETS
      ? SHEETS
      : inline === COLLAPSE && mark !== ''
        ? mark
        : (inline ?? 'none')
  if (mark !== next) panel.SetAttributeString(HIDDEN_MARK, next)
  if (inline !== COLLAPSE) panel.style.visibility = COLLAPSE
}

/**
 * restorePanel gives back a panel the guard's mark stands on. A panel drawn
 * by sheets, marked so or named by sheets, is cleared to them, whoever wrote
 * the inline value it has, and even when a script cleared the guard's
 * collapse with null already, which leaves it drawn collapsed. Any other
 * gets the inline value its mark records, and an inline value there other
 * than the guard's collapse is a later writer's, so it stands.
 */
export function restorePanel(panel: GuardPanel, sheets = false): void {
  // Unmarked panels are not the guard's; a marked one loses its mark first.
  const mark = panel.GetAttributeString(HIDDEN_MARK, '')
  if (mark === '') return
  panel.SetAttributeString(HIDDEN_MARK, '')
  if (sheets || mark === SHEETS) return clearVisibility(panel)
  if (panel.style.visibility !== COLLAPSE) return
  const before = recorded(mark)
  if (before === null) clearVisibility(panel)
  else panel.style.visibility = before
}

/**
 * ALL_MARK names the attribute on the game's HUD while a guard hides the
 * whole HUD, so a restore walks it only then: the walk reaches thousands of
 * panels, and a restore runs on every tick that hides nothing.
 */
export const ALL_MARK = 'modlock_hidden_all'

/**
 * HudParts hides and restores the game's HUD parts under one HUD, keeping the
 * whole HUD's panels between walks. Modlock's StockGuard and Hyperline's
 * resident each hold one, so both find, mark and give back the same panels.
 */
export class HudParts {
  /** whole holds the whole HUD's panels to hide, from the last walk. */
  private readonly whole: Kept<GuardPanel[]>

  /**
   * HudParts writes on hud's panels; now is the clock in seconds; HUD_PART_ALL
   * leaves kept, such as the layout that runs the guard.
   */
  constructor(
    private readonly hud: GuardPanel,
    now: () => number,
    private readonly kept: readonly GuardPanel[] = [],
  ) {
    this.whole = new Kept(
      now,
      WALK_SECONDS,
      (panels) => panels.every((panel) => panel.IsValid()),
      (last) => this.walk(last),
    )
  }

  /** hide hides part's panels, the ones the game built since included. */
  hide(part: HudPart): void {
    // A named part's panels go back to their sheets.
    if (part !== HudPart.ALL) {
      for (const panel of this.find(part, false)) hidePanel(panel, true)
      return
    }

    // The whole HUD's go back to their sheets where a named part claims them.
    if (this.hud.GetAttributeString(ALL_MARK, '') === '') {
      this.hud.SetAttributeString(ALL_MARK, '1')
    }
    for (const panel of this.whole.read()) hidePanel(panel, isNamedPart(panel))
  }

  /**
   * restore gives back every panel a mark on part's panels records, an
   * earlier script's included.
   */
  restore(part: HudPart): void {
    // A named part has its own panels to give back.
    if (part !== HudPart.ALL) {
      for (const panel of this.find(part, true)) restorePanel(panel, true)
      return
    }

    // Walk the whole HUD only while a guard hides it, then drop the mark. A
    // named part's panel goes back to its sheets under any mark.
    this.whole.forget()
    if (this.hud.GetAttributeString(ALL_MARK, '') === '') return
    const named = new Set(
      hudParts
        .filter((each) => each !== HudPart.ALL)
        .flatMap((each) => this.find(each, true)),
    )
    for (const panel of this.find(part, true)) {
      restorePanel(panel, named.has(panel))
    }
    this.hud.SetAttributeString(ALL_MARK, '')
  }

  /** restoreAll gives back every part's panels. */
  restoreAll(): void {
    for (const part of hudParts) this.restore(part)
  }

  /** find returns part's panels, to hide or to restore. */
  private find(part: HudPart, restoring: boolean): GuardPanel[] {
    const scope: Scope = { kept: this.kept, restoring }
    return finders[part]?.(this.hud, scope) ?? []
  }

  /**
   * walk returns the whole HUD's panels to hide, and gives back each panel
   * the last walk returned that now holds one that stays.
   */
  private walk(last: readonly GuardPanel[] = []): GuardPanel[] {
    const panels = this.find(HudPart.ALL, false)
    const found = new Set(panels)
    for (const panel of last) {
      if (!found.has(panel) && panel.IsValid()) {
        restorePanel(panel, isNamedPart(panel))
      }
    }
    return panels
  }
}

/** hudParts are the parts that have a finder. */
const hudParts = Object.keys(finders).map((part) => Number(part) as HudPart)

/** StockGuard hides the game's HUD parts the live screen claims. */
export class StockGuard {
  /** claims are the parts the last screen's roots hide. */
  private claims = new Set<HudPart>()
  /** applied are the parts the last tick hid. */
  private applied = new Set<HudPart>()
  /** titleAt is when the last title arrived, or -Infinity before any. */
  private titleAt = -Infinity
  /** left records a disconnect or shutdown since the last screen. */
  private left = false
  private readonly agenda: Agenda
  /** parts finds and writes the HUD's parts. */
  private readonly parts: HudParts
  /** abilities listens on the ability bar and draws the ability display. */
  private readonly abilities: AbilityHud

  /**
   * The guard writes on hud's panels, on host's clock; HUD_PART_ALL leaves
   * kept, such as the layout that runs the guard.
   */
  constructor(
    private readonly hud: GuardPanel,
    private readonly host: GuardHost,
    kept: readonly GuardPanel[] = [],
  ) {
    // A guard before this one may have left its marks; nothing is allowed
    // yet, so they all go.
    this.agenda = new Agenda((seconds, run) => host.Schedule(seconds, run))
    this.parts = new HudParts(hud, () => host.now(), kept)
    this.parts.restoreAll()

    // Handlers an earlier guard left on the bar and Tab act no more, and
    // what it drew there goes too.
    this.abilities = new AbilityHud(hud, host, WALK_SECONDS, () =>
      this.allowed(),
    )
  }

  /**
   * screen takes a screen's claims, the mods whose roots ask for clicks on
   * the ability bar, and the rows their roots show on Tab and the bar; null
   * is a relay that ended.
   */
  screen(
    parts: Iterable<HudPart> | null,
    presses: readonly string[] = [],
    rows: readonly AbilityRow[] = [],
  ): void {
    // Take the claims and renew the lease, then reconcile.
    this.claims = new Set([...(parts ?? [])].filter((part) => finders[part]))
    this.abilities.take(presses, rows)
    this.titleAt = this.host.now()
    this.left = false
    this.tick()
  }

  /** alive takes the relay's status title, which keeps the lease. */
  alive(): void {
    this.titleAt = this.host.now()
    this.tick()
  }

  /**
   * leave takes the game's word that the player is leaving: a disconnect or
   * shutdown. Nothing is allowed until the next screen.
   */
  leave(): void {
    this.left = true
    this.tick()
  }

  /**
   * allowed reports whether the screen may hold the game's HUD: a title
   * within the lease, no leave since the last screen, and no hideout.
   */
  allowed(): boolean {
    return (
      this.host.now() - this.titleAt < LEASE_SECONDS &&
      !this.left &&
      !this.hud.BHasClass(CONNECTED_TO_HIDEOUT)
    )
  }

  /**
   * tick makes the HUD match the claims: it shows each part no longer
   * wanted, hides each wanted part's panels, the ones the game built since
   * included, and ticks again while anything is hidden. Allowed comes back
   * only with a title, which ticks, so nothing needs a tick while nothing
   * is hidden.
   */
  private tick(): void {
    // Show what is no longer wanted, then hide what is.
    const want = this.allowed() ? this.claims : new Set<HudPart>()
    for (const part of this.applied) {
      if (!want.has(part)) this.parts.restore(part)
    }
    for (const part of want) this.parts.hide(part)
    this.applied = new Set(want)

    // Listen on the bar and draw the display's rows, or give them back.
    const abilities = this.abilities.apply()

    // Tick while a part is hidden, to hide it again or give it back, and
    // while a mod asks for the bar or rows are drawn, to reach panels the
    // game rebuilt.
    if (this.applied.size !== 0 || abilities) {
      this.agenda.once('tick', TICK_SECONDS, () => this.tick())
    }
  }
}
