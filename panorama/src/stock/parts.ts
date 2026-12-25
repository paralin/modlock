// The parts of the HUD a mod can hide, and the panels that draw each, as the
// game's hud.xml, its level-up layout and the Broker's popup name them.

import { HudPart } from '../../../src/wasm/ui/ui.pb.js'
import { children, type GuardPanel, top } from './panel.js'
import { everything, type Scope } from './whole.js'

/**
 * OWN_PANELS names the parts drawn by panels the HUD holds one of, by the ids
 * hud.xml gives them.
 */
const OWN_PANELS: Partial<Record<HudPart, readonly string[]>> = {
  [HudPart.SOULS]: ['gold_and_ap_container'],
  [HudPart.MINIMAP]: ['minimap_persp'],
  [HudPart.ABILITIES]: ['AbilitiesContainer'],
  // The game draws the block in hudActivePlayerStats, with the bonuses in
  // effect, and keeps an older copy of it in hudPlayerStats collapsed.
  [HudPart.STATS]: ['hudPlayerStats', 'hudActivePlayerStats'],
  // The game fades the picker out by a class once a team is joined, so
  // showing it again is safe.
  [HudPart.HERO_PICKER]: ['join_team'],
  // The ammo warnings sit beside the crosshair, not in it.
  [HudPart.CROSSHAIR]: ['crosshair'],
  [HudPart.CAST_FAILED]: ['cast_failed_box'],
  [HudPart.EVENT_INDICATORS]: ['HudEventIndicatorsPanel'],
  [HudPart.KILL_FEED]: ['DataFeed'],
  // hud.xml lays out only the friendly bar; the enemy's id is looked for
  // too, in case the game makes that bar at run time.
  [HudPart.OBJECTIVES]: [
    'objectives_health_friendly',
    'objectives_health_enemy',
    'friendly_final_objective_container',
    'enemy_final_objective_container',
  ],
  [HudPart.HINTS]: ['hintsPanel'],
  [HudPart.OFFSCREEN_ATTACKERS]: ['damage_indicator_offscreen_enemy'],
  [HudPart.DAMAGED_TARGET]: ['damage_impact'],
  [HudPart.DAMAGE_REPORT]: ['CitadelHudDamageReport'],
  [HudPart.TESTING_TOOLS]: ['hud_hero_testing'],
  [HudPart.PLAYTEST_NOTICE]: ['HudExperimentsContainer'],
  [HudPart.UNIT_MARKERS]: ['unit_indicators_v2'],
}

/** HEALTH_IDS are the panels that show the player's own health. */
const HEALTH_IDS = [
  'HudShieldsContainer',
  'hud_health_bars',
  'HealthRegenAndTotal',
]

/** AMMO_WARNING_IDS are the ammo warnings, and AMMO_IDS the counts in the crosshair. */
const AMMO_WARNING_IDS = ['out_of_ammo_label', 'low_ammo_label']
const AMMO_IDS = ['clip_status', 'ammo_panel']

/**
 * STATUS_CLASSES are the classes the game gives a crowd control indicator,
 * spelled as it spells them.
 */
const STATUS_CLASSES = [
  'Stunned',
  'Silenced',
  'Disarmed',
  'Asleep',
  'Immobolized',
]

/** Finder returns a part's panels under the game's HUD. */
export type Finder = (hud: GuardPanel, scope: Scope) => GuardPanel[]

/** finders returns each part's panels under the game's HUD. */
export const finders: Partial<Record<HudPart, Finder>> = {
  ...Object.fromEntries(
    Object.entries(OWN_PANELS).map(([part, ids]): [string, Finder] => [
      part,
      (hud) => withIds(hud, ids),
    ]),
  ),
  [HudPart.LEVEL_UP]: (hud) =>
    hud
      .FindChildTraverse('CitadelHudGameAnnouncements')
      ?.FindChildrenWithClassTraverse('LevelUpBlock') ?? [],
  [HudPart.OWN_HEALTH]: (hud) =>
    withIds(
      hud.FindChildTraverse('health_and_abilities_container'),
      HEALTH_IDS,
    ),
  // The bar's chat stays: players see all chat messages and typing there.
  [HudPart.TOP_BAR]: (hud) => {
    const bar = hud.FindChildTraverse('TopBar')
    return bar ? children(bar).filter(isTopBarPart) : []
  },
  [HudPart.AMMO]: (hud) => [
    ...withIds(hud, AMMO_WARNING_IDS),
    ...withIds(hud.FindChildTraverse('crosshair'), AMMO_IDS),
  ],
  // The corner mark sits outside the game's HUD, under the interface's root.
  [HudPart.STATUS]: (hud) => withIds(top(hud), ['DefaultStatus']),
  // The Broker's popup is under the interface's root, made each time it
  // opens; it is looked for only while the player stands at his booth.
  [HudPart.BROKER_COUNTDOWN]: (hud, { restoring }) => {
    const zone = hud
      .FindChildTraverse('context_action_container')
      ?.BHasClass('in_corrupted_shop_zone')
    return zone || restoring
      ? inside(top(hud), 'ModsCorruptContainer', 'Countdown')
      : []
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
    ...inside(hud, 'StatsAndModsContainer', 'ModsContainer'),
    ...(restoring ? withIds(hud, ['ModsContainer']) : []),
  ],
  [HudPart.QUICKBUY]: (hud) =>
    inside(hud, 'StatsAndModsContainer', 'CitadelHudQuickbuy'),
  // The game marks each status indicator with its status's class
  // (hud_event_indicator_status_impact.css), and makes one per event.
  [HudPart.STATUS_INDICATORS]: (hud) => {
    const indicators = hud.FindChildTraverse('HudEventIndicatorsPanel')
    return STATUS_CLASSES.flatMap(
      (status) => indicators?.FindChildrenWithClassTraverse(status) ?? [],
    )
  },
  // The prompt is one of the context actions, which carry no id; the
  // Broker's and the hideout's stay.
  [HudPart.SHOP_PROMPT]: (hud) =>
    hud
      .FindChildTraverse('context_action_container')
      ?.FindChildrenWithClassTraverse('action_upgrade') ?? [],
  // The game makes one toast per notice, so each new one hides on the next
  // tick. The HUD has two toast managers, its own and the announcements'
  // (citadel_hud_game_announcements.xml), so both are looked in.
  [HudPart.FLEX_SLOT_NOTICE]: (hud) =>
    toastManagers(hud).flatMap(children).filter(isFlexNotice),
  // The game shows each reminder by a class on the HUD while an unlock or
  // upgrade is waiting (hud.css's unlock_available).
  [HudPart.ABILITY_REMINDERS]: (hud) =>
    hud
      .FindChildTraverse('AbilitiesContainer')
      ?.FindChildrenWithClassTraverse('upgradeReminderUI') ?? [],
  [HudPart.ALL]: everything,
}

/**
 * NAMED_IDS are the ids of the named parts' panels under the HUD, checked for
 * each panel of a live walk in place of running every finder.
 */
const NAMED_IDS: ReadonlySet<string> = new Set([
  ...Object.values(OWN_PANELS).flat(),
  ...HEALTH_IDS,
  ...AMMO_WARNING_IDS,
  ...AMMO_IDS,
  'ModsContainer',
  'CitadelHudQuickbuy',
])

/**
 * isNamedPart reports whether panel is one of the named HUD parts under hud
 * that the game draws by its style sheets.
 */
export function isNamedPart(panel: GuardPanel): boolean {
  return (
    NAMED_IDS.has(panel.id) ||
    (panel.GetParent()?.id === 'TopBar' && isTopBarPart(panel))
  )
}

/** isTopBarPart reports whether a child of the top bar goes with it: all but its chat. */
function isTopBarPart(child: GuardPanel): boolean {
  return !child.BHasClass('ChatContainer')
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

/** withIds finds the panel with each of ids under root. */
function withIds(
  root: GuardPanel | null,
  ids: readonly string[],
): GuardPanel[] {
  return ids
    .map((id) => root?.FindChildTraverse(id) ?? null)
    .filter((panel) => panel !== null)
}

/**
 * inside finds the panel with id under the one with outer, for an id the game
 * gives more than one panel.
 */
function inside(root: GuardPanel, outer: string, id: string): GuardPanel[] {
  return withIds(root.FindChildTraverse(outer), [id])
}
