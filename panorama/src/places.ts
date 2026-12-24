// Where the parts of the game's HUD are, as the game's hud.xml, its level-up
// layout and the Broker's popup name them. Each part is a list of places, and
// each place is data: where to look, and the ids, classes or types to find
// there. The finders, the panels the game draws by its style sheets and the
// panels that stay when a mod hides the whole HUD all come from these lists.

import { HudPart } from '../../src/wasm/ui/ui.pb.js'
import { childrenOf, type GuardPanel, topOf } from './panel.js'

/**
 * HIDDEN_MARK names the attribute on each panel the guard hid. On a panel a
 * named part claims its value is "sheets"; on any other it is the inline
 * visibility the guard's collapse replaced: "none" for no inline value,
 * "visible" or "collapse". An earlier release wrote "shown" or "unseen" over
 * a panel with no inline value. The mark outlives the script, so a guard
 * that starts again gives back what an earlier one hid.
 */
export const HIDDEN_MARK = 'modlock_hidden'

/** Place is where one part's panels are. */
interface Place {
  /**
   * under names the panels to go down through first, each looked for in the
   * one before. Without it, the search starts at the game's HUD.
   */
  readonly under?: readonly string[]
  /** outside starts the search at the interface's root, above the HUD. */
  readonly outside?: boolean
  /** beside starts at the panel that sits with the one that has this id. */
  readonly beside?: readonly [id: string, sibling: string]

  /** ids are the panels with these ids. */
  readonly ids?: readonly string[]
  /** classes are the panels with any of these classes. */
  readonly classes?: readonly string[]
  /** wraps are the children that are, or hold, a panel of this type. */
  readonly wraps?: string
  /** but is every child without this class. */
  readonly but?: string

  /** near looks only while the HUD's panel with id has the class. */
  readonly near?: { readonly id: string; readonly class: string }
  /** mended looks only for a restore, for what an earlier release hid. */
  readonly mended?: boolean
}

/** BUBBLES is the class of the top bar's chat, which players keep reading. */
const BUBBLES = 'ChatContainer'

/** FLEX_NOTICE is the panel type of the game's flex slot notice. */
const FLEX_NOTICE = 'CitadelFlexUnlockMessage'

/** places lists where each part's panels are. */
const places: Partial<Record<HudPart, readonly Place[]>> = {
  [HudPart.LEVEL_UP]: [
    { under: ['CitadelHudGameAnnouncements'], classes: ['LevelUpBlock'] },
  ],
  [HudPart.OWN_HEALTH]: [
    {
      under: ['health_and_abilities_container'],
      ids: ['HudShieldsContainer', 'hud_health_bars', 'HealthRegenAndTotal'],
    },
  ],
  [HudPart.TOP_BAR]: [{ under: ['TopBar'], but: BUBBLES }],
  [HudPart.AMMO]: [
    { ids: ['out_of_ammo_label', 'low_ammo_label'] },
    { under: ['crosshair'], ids: ['clip_status', 'ammo_panel'] },
  ],
  [HudPart.SOULS]: [{ ids: ['gold_and_ap_container'] }],
  [HudPart.MINIMAP]: [{ ids: ['minimap_persp'] }],
  [HudPart.ABILITIES]: [{ ids: ['AbilitiesContainer'] }],
  // The game draws the block in hudActivePlayerStats, with the bonuses in
  // effect, and keeps an older copy of it in hudPlayerStats collapsed.
  [HudPart.STATS]: [{ ids: ['hudPlayerStats', 'hudActivePlayerStats'] }],
  // The corner mark sits outside the game's HUD, under the interface's root.
  [HudPart.STATUS]: [{ outside: true, ids: ['DefaultStatus'] }],
  // The game fades the picker out by a class once a team is joined, so
  // showing it again is safe.
  [HudPart.HERO_PICKER]: [{ ids: ['join_team'] }],
  // The Broker's popup is under the interface's root, made each time it
  // opens; it is looked for only while the player stands at his booth.
  [HudPart.BROKER_COUNTDOWN]: [
    {
      outside: true,
      under: ['ModsCorruptContainer'],
      ids: ['Countdown'],
      near: {
        id: 'context_action_container',
        class: 'in_corrupted_shop_zone',
      },
    },
  ],
  // Each player's minimap icon, and the player's own view cone, carry the
  // player class (hud_minimap.xml's MinimapPlayerSnippet).
  [HudPart.MINIMAP_PLAYERS]: [
    { under: ['minimap_persp'], classes: ['player'] },
  ],
  // The hero shop lays out a ModsContainer of its own earlier in hud.xml,
  // so the item slots are found by their place beside the stats. Releases
  // before this one hid the shop's, so a restore gives that one back too.
  [HudPart.INVENTORY]: [
    { under: ['StatsAndModsContainer'], ids: ['ModsContainer'] },
    { ids: ['ModsContainer'], mended: true },
  ],
  [HudPart.QUICKBUY]: [
    { under: ['StatsAndModsContainer'], ids: ['CitadelHudQuickbuy'] },
  ],
  // The ammo warnings sit beside the crosshair, not in it.
  [HudPart.CROSSHAIR]: [{ ids: ['crosshair'] }],
  [HudPart.CAST_FAILED]: [{ ids: ['cast_failed_box'] }],
  [HudPart.EVENT_INDICATORS]: [{ ids: ['HudEventIndicatorsPanel'] }],
  // The game marks each status indicator with its status's class, spelled as
  // here (hud_event_indicator_status_impact.css), and makes one per event.
  [HudPart.STATUS_INDICATORS]: [
    {
      under: ['HudEventIndicatorsPanel'],
      classes: ['Stunned', 'Silenced', 'Disarmed', 'Asleep', 'Immobolized'],
    },
  ],
  [HudPart.KILL_FEED]: [{ ids: ['DataFeed'] }],
  // hud.xml lays out only the friendly bar; the enemy's id is looked for
  // too, in case the game makes that bar at run time.
  [HudPart.OBJECTIVES]: [
    {
      ids: [
        'objectives_health_friendly',
        'objectives_health_enemy',
        'friendly_final_objective_container',
        'enemy_final_objective_container',
      ],
    },
  ],
  [HudPart.HINTS]: [{ ids: ['hintsPanel'] }],
  [HudPart.OFFSCREEN_ATTACKERS]: [
    { ids: ['damage_indicator_offscreen_enemy'] },
  ],
  [HudPart.DAMAGED_TARGET]: [{ ids: ['damage_impact'] }],
  [HudPart.DAMAGE_REPORT]: [{ ids: ['CitadelHudDamageReport'] }],
  [HudPart.TESTING_TOOLS]: [{ ids: ['hud_hero_testing'] }],
  [HudPart.PLAYTEST_NOTICE]: [{ ids: ['HudExperimentsContainer'] }],
  // The prompt is one of the context actions, which carry no id; the
  // Broker's and the hideout's stay.
  [HudPart.SHOP_PROMPT]: [
    { under: ['context_action_container'], classes: ['action_upgrade'] },
  ],
  [HudPart.UNIT_MARKERS]: [{ ids: ['unit_indicators_v2'] }],
  // The game makes one toast per notice, so each new one hides on the next
  // tick. The HUD has two toast managers, the announcements'
  // (citadel_hud_game_announcements.xml) and its own, which hud.xml lays out
  // beside the escape menu.
  [HudPart.FLEX_SLOT_NOTICE]: [
    {
      under: ['CitadelHudGameAnnouncements', 'ToastManager'],
      wraps: FLEX_NOTICE,
    },
    { beside: ['EscapeMenu', 'ToastManager'], wraps: FLEX_NOTICE },
  ],
  // The game shows each reminder by a class on the HUD while an unlock or
  // upgrade is waiting (hud.css's unlock_available).
  [HudPart.ABILITY_REMINDERS]: [
    { under: ['AbilitiesContainer'], classes: ['upgradeReminderUI'] },
  ],
}

/** Scope is what a finder knows beyond the game's HUD. */
export interface Scope {
  /** kept are panels HUD_PART_ALL leaves, beside those stays names. */
  readonly kept: readonly GuardPanel[]
  /**
   * restoring is a restore: it finds every panel a mark may stand on, not
   * only those to hide now.
   */
  readonly restoring: boolean
}

/** Finder returns a part's panels under the game's HUD. */
export type Finder = (hud: GuardPanel, scope: Scope) => GuardPanel[]

/** finders returns each part's panels under the game's HUD. */
export const finders: Partial<Record<HudPart, Finder>> = {
  ...Object.fromEntries(
    Object.entries(places).map(([part, list]): [string, Finder] => [
      part,
      (hud, scope) => list.flatMap((place) => find(hud, place, scope)),
    ]),
  ),
  [HudPart.ALL]: everything,
}

/** find returns the panels at one place. */
function find(hud: GuardPanel, place: Place, scope: Scope): GuardPanel[] {
  // Look now only where the place's condition holds; a restore always looks.
  const { near } = place
  if (place.mended && !scope.restoring) return []
  if (near && !scope.restoring) {
    if (!hud.FindChildTraverse(near.id)?.BHasClass(near.class)) return []
  }

  // Go to where the search starts.
  let root: GuardPanel | null = place.outside ? topOf(hud) : hud
  if (place.beside) {
    const [id, sibling] = place.beside
    root = hud.FindChildTraverse(id)?.GetParent()?.FindChild(sibling) ?? null
  }
  for (const id of place.under ?? []) root = root?.FindChildTraverse(id) ?? null
  if (!root) return []

  // Take what the place names there.
  const { but, wraps } = place
  const at = root
  const children = but || wraps ? childrenOf(at) : []
  return [
    ...(place.ids ?? []).flatMap((id) => at.FindChildTraverse(id) ?? []),
    ...(place.classes ?? []).flatMap((name) =>
      at.FindChildrenWithClassTraverse(name),
    ),
    ...children.filter((child) =>
      but
        ? !child.BHasClass(but)
        : child.paneltype === wraps || child.GetChild(0)?.paneltype === wraps,
    ),
  ]
}

/** sheetIds are the ids of the HUD's own panels that a named part hides. */
const sheetIds: ReadonlySet<string> = new Set(
  Object.values(places)
    .flat()
    .flatMap(({ outside, ids = [] }) => (outside ? [] : ids)),
)

/**
 * isNamedPart reports whether panel, one the whole HUD's walk reached, belongs
 * to a named part, which the game draws by its style sheets. It asks the panel
 * alone, since running every finder would cost a search each.
 */
export function isNamedPart(panel: GuardPanel): boolean {
  if (sheetIds.has(panel.id)) return true
  return panel.GetParent()?.id === 'TopBar' && !panel.BHasClass(BUBBLES)
}

/**
 * KEPT_IDS are the exact panel ids HUD_PART_ALL leaves: the game's chat,
 * the history and text box Enter opens (Chat) and the top bar's bubbles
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

/** KEPT_PREFIX matches Modlock's and Hyperline's own interface panels. */
const KEPT_PREFIX = /^(Modlock|Hyperline)/

/** KEPT_DEPTH is how many levels below the HUD those panels are looked for. */
const KEPT_DEPTH = 2

/**
 * KEPT_CLASS names the panel HUD_PART_ALL leaves that hud.xml gives no id:
 * the ping and chat wheels, which open while their key is held.
 */
const KEPT_CLASS = 'RadialsRoot'

/** WALK_LIMIT bounds the panels a walk of the whole HUD looks at. */
const WALK_LIMIT = 20000

/** stays reports whether HUD_PART_ALL leaves panel by its id or its class. */
function stays(panel: GuardPanel): boolean {
  return (
    KEPT_PREFIX.test(panel.id) ||
    KEPT_IDS.has(panel.id) ||
    panel.BHasClass(KEPT_CLASS)
  )
}

/**
 * everything returns the game's HUD panels beside the way down to the
 * panels that stay: those stays names and kept. Hiding them hides the
 * whole HUD but those. A restore also walks the whole HUD to take each marked
 * panel it passes, so a panel now on the way, or one an earlier guard hid,
 * comes back too.
 */
function everything(hud: GuardPanel, { kept, restoring }: Scope): GuardPanel[] {
  // Mark the way down to each panel that stays.
  const [found, marked] = restoring ? walkWhole(hud, kept) : [findKept(hud), []]
  const way = new Set<GuardPanel>()
  for (const panel of [...kept, ...found]) {
    let at: GuardPanel | null = panel
    for (; at && at !== hud; at = at.GetParent()) way.add(at)
  }

  // Take every panel beside it.
  const beside = (parent: GuardPanel): GuardPanel[] =>
    childrenOf(parent).flatMap((child) => {
      if (stays(child) || kept.includes(child)) return []
      return way.has(child) ? beside(child) : [child]
    })
  return [...beside(hud), ...marked]
}

/**
 * walkWhole walks the whole HUD level by level and returns the panels that
 * stay, without looking inside them, and those that carry a mark.
 */
function walkWhole(
  hud: GuardPanel,
  kept: readonly GuardPanel[],
): [found: GuardPanel[], marked: GuardPanel[]] {
  // Walk level by level, going no deeper into a panel that stays.
  const found: GuardPanel[] = []
  const marked: GuardPanel[] = []
  const queue = [hud]
  for (let next = 0; next < queue.length && next < WALK_LIMIT; next++) {
    for (const child of childrenOf(queue[next]!)) {
      const stands = stays(child) || kept.includes(child)
      ;(stands ? found : queue).push(child)
      if (child.GetAttributeString(HIDDEN_MARK, '') !== '') marked.push(child)
    }
  }
  return [found, marked]
}

/**
 * findKept returns the panels that stay without walking the whole HUD, which a
 * live hide would do every second: the game finds the ids and the class, and
 * only the top levels are searched for Modlock's and Hyperline's panels.
 */
function findKept(hud: GuardPanel): GuardPanel[] {
  const named = [...KEPT_IDS].flatMap((id) => hud.FindChildTraverse(id) ?? [])
  const scan = (parent: GuardPanel, depth: number): GuardPanel[] =>
    childrenOf(parent).flatMap((child) => {
      if (KEPT_PREFIX.test(child.id)) return [child]
      const inside = depth > 1 && !KEPT_IDS.has(child.id)
      return inside ? scan(child, depth - 1) : []
    })
  return [
    ...named,
    ...hud.FindChildrenWithClassTraverse(KEPT_CLASS),
    ...scan(hud, KEPT_DEPTH),
  ]
}
