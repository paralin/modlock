// The game's HUD panels persist from game to game, so a part a screen hides
// stays hidden in every later game, ranked matches included, unless something
// shows it again. The stock guard is the one writer of those panels. It
// reconciles on a level rather than on events: every tick it hides what the
// live screen claims while it is allowed to, and shows again everything its
// marks record otherwise, so a lost event, a reloaded script or a server that
// just goes away is undone by the next tick. Its states and the rules they
// keep are in ../StockGuard.tla.

import { type AbilityRow, HudPart } from '../../src/wasm/ui/ui.pb.js'
import { children } from './abilities.js'
import { type AbilityHost, AbilityHud } from './ability-hud.js'
import { clearVisibility } from './visibility.js'

export { BAR_GATE, BAR_MARK, SAME_CLICK_SECONDS } from './ability-hud.js'

/** GuardPanel is the part of a game panel the guard uses. */
export interface GuardPanel {
  readonly id: string
  readonly paneltype: string
  visible: boolean
  hittest: boolean
  readonly style: Record<string, string | null>
  IsValid(): boolean
  FindChild(id: string): GuardPanel | null
  FindChildTraverse(id: string): GuardPanel | null
  FindChildrenWithClassTraverse(name: string): GuardPanel[]
  GetChildCount(): number
  GetChild(index: number): GuardPanel | null
  BHasClass(name: string): boolean
  GetParent(): GuardPanel | null
  GetAttributeString(name: string, fallback: string): string
  SetAttributeString(name: string, value: string): void
  SetImage(path: string): void
  SetPanelEvent(event: string, handler: () => void): void
  ClearPanelEvent(event: string): void
  DeleteAsync(seconds: number): void
}

/** GuardHost is the guard's clock, and what its ability bar and display reach. */
export interface GuardHost extends AbilityHost {
  /** Schedule runs callback once after seconds, as $.Schedule does. */
  Schedule(seconds: number, callback: () => void): void
}

/**
 * HIDDEN_MARK names the attribute on each panel the guard hid. On a panel a
 * named part claims its value is "sheets"; on any other it is the inline
 * visibility the guard's collapse replaced: "none" for no inline value,
 * "visible" or "collapse". An earlier release wrote "shown" or "unseen" over
 * a panel with no inline value. The mark outlives the script, so a guard
 * that starts again gives back what an earlier one hid.
 */
export const HIDDEN_MARK = 'modlock_hidden'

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
 * KEPT_EXACT_IDS are the exact panel ids HUD_PART_ALL leaves: the game's chat,
 * the history and text box Enter opens (Chat) and the top bar's bubbles
 * (Team1Chat, Team2Chat); and the menus the player opens with the layers that
 * draw them, as hud.xml lays them out: the escape menu with the party beside
 * it, the hero shop, popups, context menus, tooltips and the cover the game
 * fades in from. A menu the guard hid would still open and take the keys,
 * unseen, so Esc and Enter would seem to do nothing.
 */
const KEPT_EXACT_IDS = [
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
] as const

/** KEPT_PREFIX matches Modlock's and Hyperline's own interface panels. */
const KEPT_PREFIX = /^(Modlock|Hyperline)/

/** KEPT_ID matches any panel id HUD_PART_ALL leaves. */
const KEPT_ID =
  /^(Modlock|Hyperline|(Chat|Team[12]Chat|EscapeMenu|CitadelPartyContainer|CitadelHudHeroShop|PopupManager|ContextMenuManager|TooltipManager|LoadInFadeCover)$)/

/**
 * KEPT_PREFIX_DEPTH is how many levels below hud a live walk scans for
 * Modlock* or Hyperline* panels without walking the whole HUD tree.
 */
const KEPT_PREFIX_DEPTH = 2

/**
 * KEPT_CLASS names the panel HUD_PART_ALL leaves that hud.xml gives no id:
 * the ping and chat wheels, which open while their key is held.
 */
const KEPT_CLASS = 'RadialsRoot'

/**
 * NAMED_PART_IDS are the ids of the named HUD parts under hud whose panels the
 * game draws by its style sheets, checked in O(1) during a live whole-HUD walk
 * instead of re-running every named finder.
 */
const NAMED_PART_IDS: ReadonlySet<string> = new Set([
  'HudShieldsContainer',
  'hud_health_bars',
  'HealthRegenAndTotal',
  'out_of_ammo_label',
  'low_ammo_label',
  'clip_status',
  'ammo_panel',
  'gold_and_ap_container',
  'minimap_persp',
  'AbilitiesContainer',
  'hudPlayerStats',
  'hudActivePlayerStats',
  'join_team',
  'ModsContainer',
  'CitadelHudQuickbuy',
  'crosshair',
  'cast_failed_box',
  'HudEventIndicatorsPanel',
  'DataFeed',
  'objectives_health_friendly',
  'objectives_health_enemy',
  'friendly_final_objective_container',
  'enemy_final_objective_container',
  'hintsPanel',
  'damage_indicator_offscreen_enemy',
  'damage_impact',
  'CitadelHudDamageReport',
  'hud_hero_testing',
  'HudExperimentsContainer',
  'unit_indicators_v2',
])

/** WALK_LIMIT bounds the panels a walk of the whole HUD looks at. */
const WALK_LIMIT = 20000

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

/** Scope is what a finder knows beyond the game's HUD. */
export interface Scope {
  /** kept are panels HUD_PART_ALL leaves, beside those KEPT_ID names. */
  readonly kept: readonly GuardPanel[]
  /**
   * restoring is a restore: it finds every panel a mark may stand on, not
   * only those to hide now.
   */
  readonly restoring: boolean
}

/** STATUS_CLASSES are the classes the game gives a crowd control indicator, spelled as it spells them. */
const STATUS_CLASSES = [
  'Stunned',
  'Silenced',
  'Disarmed',
  'Asleep',
  'Immobolized',
]

/** OBJECTIVE_IDS are the panels that show each team's objectives. */
const OBJECTIVE_IDS = [
  'objectives_health_friendly',
  'objectives_health_enemy',
  'friendly_final_objective_container',
  'enemy_final_objective_container',
]

/** Finder returns a part's panels under the game's HUD. */
export type Finder = (hud: GuardPanel, scope: Scope) => GuardPanel[]

/**
 * finders returns each part's panels under the game's HUD, as the game's
 * hud.xml, its level-up layout and the Broker's popup name them.
 */
export const finders: Partial<Record<HudPart, Finder>> = {
  [HudPart.LEVEL_UP]: (hud) =>
    hud
      .FindChildTraverse('CitadelHudGameAnnouncements')
      ?.FindChildrenWithClassTraverse('LevelUpBlock') ?? [],
  [HudPart.OWN_HEALTH]: (hud) => {
    const health = hud.FindChildTraverse('health_and_abilities_container')
    return ['HudShieldsContainer', 'hud_health_bars', 'HealthRegenAndTotal']
      .map((id) => health?.FindChildTraverse(id) ?? null)
      .filter((panel) => panel !== null)
  },
  // The bar's chat stays: players see all chat messages and typing there.
  [HudPart.TOP_BAR]: (hud) => {
    const bar = hud.FindChildTraverse('TopBar')
    const parts: GuardPanel[] = []
    for (let index = 0; index < (bar?.GetChildCount() ?? 0); index++) {
      const part = bar!.GetChild(index)
      if (part && !part.BHasClass('ChatContainer')) {
        parts.push(part)
      }
    }
    return parts
  },
  [HudPart.AMMO]: (hud) => {
    const ammo = ['out_of_ammo_label', 'low_ammo_label'].map((id) =>
      hud.FindChildTraverse(id),
    )
    const crosshair = hud.FindChildTraverse('crosshair')
    ammo.push(
      ...['clip_status', 'ammo_panel'].map(
        (id) => crosshair?.FindChildTraverse(id) ?? null,
      ),
    )
    return ammo.filter((panel) => panel !== null)
  },
  [HudPart.SOULS]: (hud) => ownPanel(hud, 'gold_and_ap_container'),
  [HudPart.MINIMAP]: (hud) => ownPanel(hud, 'minimap_persp'),
  [HudPart.ABILITIES]: (hud) => ownPanel(hud, 'AbilitiesContainer'),
  // The game draws the block in hudActivePlayerStats, with the bonuses in
  // effect, and keeps an older copy of it in hudPlayerStats collapsed.
  [HudPart.STATS]: (hud) => [
    ...ownPanel(hud, 'hudPlayerStats'),
    ...ownPanel(hud, 'hudActivePlayerStats'),
  ],
  // The corner mark sits outside the game's HUD, under the interface's root.
  [HudPart.STATUS]: (hud) => ownPanel(top(hud), 'DefaultStatus'),
  // The game fades the picker out by a class once a team is joined, so
  // showing it again is safe.
  [HudPart.HERO_PICKER]: (hud) => ownPanel(hud, 'join_team'),
  // The Broker's popup is under the interface's root, made each time it
  // opens; it is looked for only while the player stands at his booth.
  [HudPart.BROKER_COUNTDOWN]: (hud, { restoring }) => {
    // Look only at the booth, unless restoring, then find the countdown.
    const zone = hud
      .FindChildTraverse('context_action_container')
      ?.BHasClass('in_corrupted_shop_zone')
    if (!zone && !restoring) return []
    const popup = top(hud).FindChildTraverse('ModsCorruptContainer')
    const countdown = popup?.FindChildTraverse('Countdown')
    return countdown ? [countdown] : []
  },
  // Each player's minimap icon, and the player's own view cone, carry the
  // player class (hud_minimap.xml's MinimapPlayerSnippet).
  [HudPart.MINIMAP_PLAYERS]: (hud) =>
    hud
      .FindChildTraverse('minimap_persp')
      ?.FindChildrenWithClassTraverse('player') ?? [],
  // The hero shop lays out a ModsContainer of its own earlier in hud.xml,
  // so the item slots are found by their place beside the stats. Releases
  // before this one hid the shop's, so a restore gives that one back too.
  [HudPart.INVENTORY]: (hud, { restoring }) => [
    ...placed(hud, 'StatsAndModsContainer', 'ModsContainer'),
    ...(restoring ? ownPanel(hud, 'ModsContainer') : []),
  ],
  [HudPart.QUICKBUY]: (hud) =>
    placed(hud, 'StatsAndModsContainer', 'CitadelHudQuickbuy'),
  // The ammo warnings sit beside the crosshair, not in it.
  [HudPart.CROSSHAIR]: (hud) => ownPanel(hud, 'crosshair'),
  [HudPart.CAST_FAILED]: (hud) => ownPanel(hud, 'cast_failed_box'),
  [HudPart.EVENT_INDICATORS]: (hud) => ownPanel(hud, 'HudEventIndicatorsPanel'),
  // The game marks each status indicator with its status's class
  // (hud_event_indicator_status_impact.css), and makes one per event.
  [HudPart.STATUS_INDICATORS]: (hud) => {
    const indicators = hud.FindChildTraverse('HudEventIndicatorsPanel')
    return STATUS_CLASSES.flatMap(
      (status) => indicators?.FindChildrenWithClassTraverse(status) ?? [],
    )
  },
  [HudPart.KILL_FEED]: (hud) => ownPanel(hud, 'DataFeed'),
  // hud.xml lays out only the friendly bar; the enemy's id is looked for
  // too, in case the game makes that bar at run time.
  [HudPart.OBJECTIVES]: (hud) =>
    OBJECTIVE_IDS.flatMap((id) => ownPanel(hud, id)),
  [HudPart.HINTS]: (hud) => ownPanel(hud, 'hintsPanel'),
  [HudPart.OFFSCREEN_ATTACKERS]: (hud) =>
    ownPanel(hud, 'damage_indicator_offscreen_enemy'),
  [HudPart.DAMAGED_TARGET]: (hud) => ownPanel(hud, 'damage_impact'),
  [HudPart.DAMAGE_REPORT]: (hud) => ownPanel(hud, 'CitadelHudDamageReport'),
  [HudPart.TESTING_TOOLS]: (hud) => ownPanel(hud, 'hud_hero_testing'),
  [HudPart.PLAYTEST_NOTICE]: (hud) => ownPanel(hud, 'HudExperimentsContainer'),
  // The prompt is one of the context actions, which carry no id; the
  // Broker's and the hideout's stay.
  [HudPart.SHOP_PROMPT]: (hud) =>
    hud
      .FindChildTraverse('context_action_container')
      ?.FindChildrenWithClassTraverse('action_upgrade') ?? [],
  [HudPart.UNIT_MARKERS]: (hud) => ownPanel(hud, 'unit_indicators_v2'),
  // The game makes one toast per notice, so each new one hides on the next
  // tick. The HUD has two toast managers, its own and the announcements'
  // (citadel_hud_game_announcements.xml), so both are looked in.
  [HudPart.FLEX_SLOT_NOTICE]: (hud) =>
    toastManagers(hud).flatMap((toasts) => {
      const notices: GuardPanel[] = []
      for (let index = 0; index < toasts.GetChildCount(); index++) {
        const toast = toasts.GetChild(index)
        if (toast && isFlexNotice(toast)) notices.push(toast)
      }
      return notices
    }),
  // The game shows each reminder by a class on the HUD while an unlock or
  // upgrade is waiting (hud.css's unlock_available).
  [HudPart.ABILITY_REMINDERS]: (hud) =>
    hud
      .FindChildTraverse('AbilitiesContainer')
      ?.FindChildrenWithClassTraverse('upgradeReminderUI') ?? [],
  [HudPart.ALL]: (hud, scope) => everything(hud, scope),
}

/**
 * isNamedPart reports whether panel is one of the named HUD parts under hud
 * that the game draws by its style sheets.
 */
function isNamedPart(panel: GuardPanel): boolean {
  if (NAMED_PART_IDS.has(panel.id)) return true
  return panel.GetParent()?.id === 'TopBar' && !panel.BHasClass('ChatContainer')
}

/**
 * findKept finds the panels under hud that stay when hiding HUD_PART_ALL
 * without walking the whole HUD tree: exact kept ids and KEPT_CLASS use
 * native lookups, and Modlock* / Hyperline* panels are scanned to
 * KEPT_PREFIX_DEPTH levels below hud.
 */
function findKept(hud: GuardPanel, kept: readonly GuardPanel[]): GuardPanel[] {
  // Collect the caller's kept panels, exact kept ids, and the radial class.
  const found = [...kept]
  for (const id of KEPT_EXACT_IDS) {
    const panel = hud.FindChildTraverse(id)
    if (panel) found.push(panel)
  }
  found.push(...hud.FindChildrenWithClassTraverse(KEPT_CLASS))

  // Scan shallow levels for Modlock* and Hyperline* panels without descending
  // into deep game subtrees.
  const scan = (parent: GuardPanel, depth: number) => {
    for (const child of children(parent)) {
      if (KEPT_PREFIX.test(child.id)) found.push(child)
      else if (depth > 1 && !KEPT_ID.test(child.id)) scan(child, depth - 1)
    }
  }
  scan(hud, KEPT_PREFIX_DEPTH)
  return found
}

/**
 * everything returns the game's HUD panels beside the way down to the
 * panels that stay: those KEPT_ID names and kept. Hiding them hides the
 * whole HUD but those. A restore also walks the whole HUD to take each marked
 * panel it passes, so a panel now on the way, or one an earlier guard hid,
 * comes back too.
 */
function everything(hud: GuardPanel, { kept, restoring }: Scope): GuardPanel[] {
  // Find the panels that stay: a live hide avoids walking the whole HUD tree,
  // while a restore walks level by level to lift every mark left anywhere.
  const stays = (panel: GuardPanel) =>
    KEPT_ID.test(panel.id) ||
    panel.BHasClass(KEPT_CLASS) ||
    kept.includes(panel)
  const found = restoring ? [...kept] : findKept(hud, kept)
  const marked: GuardPanel[] = []
  if (restoring) {
    const queue = [hud]
    for (let next = 0; next < queue.length && next < WALK_LIMIT; next++) {
      for (const child of children(queue[next]!)) {
        if (stays(child)) found.push(child)
        else queue.push(child)
        if (child.GetAttributeString(HIDDEN_MARK, '') !== '') {
          marked.push(child)
        }
      }
    }
  }

  // Mark the way down to each, then take every panel beside it.
  const way = new Set<GuardPanel>()
  for (const panel of found) {
    for (
      let at: GuardPanel | null = panel;
      at && at !== hud;
      at = at.GetParent()
    )
      way.add(at)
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
 * toastManagers returns the HUD's toast managers: the announcements' one and
 * the HUD's own, which hud.xml lays out beside the escape menu.
 */
function toastManagers(hud: GuardPanel): GuardPanel[] {
  const announced = hud
    .FindChildTraverse('CitadelHudGameAnnouncements')
    ?.FindChildTraverse('ToastManager')
  const menus = hud.FindChildTraverse('EscapeMenu')?.GetParent()
  const own = menus?.FindChild('ToastManager')
  return [...new Set([announced, own])].filter((panel) => panel != null)
}

/** isFlexNotice reports whether a toast is, or wraps, a flex slot's notice. */
function isFlexNotice(toast: GuardPanel): boolean {
  return (
    toast.paneltype === FLEX_NOTICE ||
    toast.GetChild(0)?.paneltype === FLEX_NOTICE
  )
}

/** FLEX_NOTICE is the panel type of the game's flex slot notice. */
const FLEX_NOTICE = 'CitadelFlexUnlockMessage'

/** top returns the root of the interface panel sits in. */
function top(panel: GuardPanel): GuardPanel {
  let root = panel
  for (let up = root.GetParent(); up; up = up.GetParent()) root = up
  return root
}

/** ownPanel finds the one panel with id under the game's HUD. */
function ownPanel(hud: GuardPanel, id: string): GuardPanel[] {
  const panel = hud.FindChildTraverse(id)
  return panel ? [panel] : []
}

/**
 * placed finds the panel with the last of ids under the game's HUD, each id
 * looked for under the one before, for an id hud.xml gives more than one
 * panel.
 */
function placed(hud: GuardPanel, ...ids: string[]): GuardPanel[] {
  let panel: GuardPanel | null = hud
  for (const id of ids) panel = panel?.FindChildTraverse(id) ?? null
  return panel ? [panel] : []
}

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
  /**
   * walked holds the whole HUD's panels from the last walk, and when.
   */
  private walked: {
    panels: GuardPanel[]
    at: number
  } | null = null

  /**
   * HudParts writes on hud's panels; now is the clock in seconds; HUD_PART_ALL
   * leaves kept, such as the layout that runs the guard.
   */
  constructor(
    private readonly hud: GuardPanel,
    private readonly now: () => number,
    private readonly kept: readonly GuardPanel[] = [],
  ) {}

  /** hide hides part's panels, the ones the game built since included. */
  hide(part: HudPart): void {
    // A named part's panels go back to their sheets.
    if (part !== HudPart.ALL) {
      for (const panel of finders[part]?.(this.hud, this.scope(false)) ?? [])
        hidePanel(panel, true)
      return
    }

    // The whole HUD's go back to their sheets where a named part claims them.
    if (this.hud.GetAttributeString(ALL_MARK, '') === '')
      this.hud.SetAttributeString(ALL_MARK, '1')
    const { panels } = this.walk()
    for (const panel of panels) hidePanel(panel, isNamedPart(panel))
  }

  /**
   * restore gives back every panel a mark on part's panels records, an
   * earlier script's included.
   */
  restore(part: HudPart): void {
    if (part === HudPart.ALL) {
      // Walk the whole HUD only while a guard hides it, then drop the mark.
      // A named part's panel goes back to its sheets under any mark.
      this.walked = null
      if (this.hud.GetAttributeString(ALL_MARK, '') === '') return
      const named = this.named(true)
      for (const panel of everything(this.hud, this.scope(true)))
        restorePanel(panel, named.has(panel))
      this.hud.SetAttributeString(ALL_MARK, '')
      return
    }
    for (const panel of finders[part]?.(this.hud, this.scope(true)) ?? [])
      restorePanel(panel, true)
  }

  /** restoreAll gives back every part's panels. */
  restoreAll(): void {
    for (const part of Object.keys(finders)) this.restore(Number(part))
  }

  /** scope is what a finder knows beyond the HUD. */
  private scope(restoring: boolean): Scope {
    return { kept: this.kept, restoring }
  }

  /**
   * named returns the panels the named parts find, which the game draws by
   * their sheets.
   */
  private named(restoring: boolean): Set<GuardPanel> {
    const named = new Set<GuardPanel>()
    for (const [part, finder] of Object.entries(finders)) {
      if (Number(part) === HudPart.ALL) continue
      for (const panel of finder?.(this.hud, this.scope(restoring)) ?? [])
        named.add(panel)
    }
    return named
  }

  /**
   * walk returns the whole HUD's panels to hide, kept from the last walk
   * while they are valid and newer than WALK_SECONDS; a walk that no longer
   * finds a panel the last one did, which now holds a panel that stays,
   * gives it back.
   */
  private walk(): { panels: GuardPanel[] } {
    // Keep the last walk while it is new and whole.
    const now = this.now()
    const last = this.walked
    if (
      last &&
      now - last.at < WALK_SECONDS &&
      last.panels.every((panel) => panel.IsValid())
    ) {
      return last
    }

    // Walk again, giving back what the walk no longer hides.
    const panels = everything(this.hud, this.scope(false))
    const found = new Set(panels)
    for (const panel of last?.panels ?? []) {
      if (!found.has(panel) && panel.IsValid())
        restorePanel(panel, isNamedPart(panel))
    }
    this.walked = { panels, at: this.now() }
    return this.walked
  }
}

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
  /** ticking records that a tick is scheduled. */
  private ticking = false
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
    if ((this.applied.size !== 0 || abilities) && !this.ticking) {
      this.ticking = true
      this.host.Schedule(TICK_SECONDS, () => {
        this.ticking = false
        this.tick()
      })
    }
  }
}
