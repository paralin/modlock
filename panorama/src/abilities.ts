// The game draws each ability icon on Tab and on the ability bar from the
// hero's own data, found by slot, so a hero holding an ability a mod gave it
// shows the hero's standard picture on Tab and no upgrades anywhere. The
// ability display draws what a root's ability_display names over those icons
// instead: on each Tab row it matches, the named picture over the game's, the
// ring and the read-only pips by the upgrades, and the game's own ability
// window on hover; on the player's own ability bar, the frame, ring, cooldown
// shade and pips by the upgrades. Every write is marked on the panel, or is
// a panel of its own, so a restore gives back what any guard drew. The
// pictures and shapes are the game's own, from its hud_ability_icon style
// sheet and layout.

import type { AbilityRow } from '../../src/wasm/ui/ui.pb.js'
import { Kept } from './agenda.js'
import { childrenOf, type GuardPanel } from './panel.js'
import { clearVisibility } from './visibility.js'

export { childrenOf as children } from './panel.js'

/** BAR_DEPTH bounds how deep under hud_signature the bar's icons and pips are looked for. */
export const BAR_DEPTH = 8

/** ROW_DEPTH bounds how deep under a top bar team its player rows are looked for. */
const ROW_DEPTH = 6

/** TIERS are the upgrades an ability takes after its unlock. */
const TIERS = [1, 2, 3]

/** ICONS names a Tab row's four ability icons, in slot order. */
const ICONS = [
  'AbilityButton1',
  'AbilityButton2',
  'AbilityButton3',
  'AbilityButton4',
]

/** DISPLAY_IMAGE names the picture the display lays beside an icon's own. */
export const DISPLAY_IMAGE = 'ModlockAbilityImage'

/**
 * DISPLAY_COVER names the panel the display lays over a whole Tab icon,
 * which takes the hover in place of the icon's parts: their own handlers,
 * such as the sub-ability's, stay as the game's layout set them.
 */
export const DISPLAY_COVER = 'ModlockAbilityCover'

/**
 * DRAWN_MARK names the attribute on each game panel the display styled,
 * holding what it drew, so it writes again only on a change and a restore
 * finds it.
 */
export const DRAWN_MARK = 'modlock_drawn'

/** ABILITY and PLAYER name the cover's attributes its hover reads. */
const ABILITY = 'modlock_ability'
const PLAYER = 'modlock_player'

/** PIP_ON and PIP_OFF are the game's read-only pip colors: its deadlockGreen once bought, else black. */
const PIP_ON = '#69e799'
const PIP_OFF = 'black'

/** NO_WASH is a transparent color. */
const NO_WASH = '#00000000'

/** FRAMES is where the game's ability frame pictures are. */
const FRAMES = 's2r://panorama/images/hud/core/'

/** DisplayHost is what the display reaches beyond the panels. */
export interface DisplayHost {
  /**
   * create makes a panel of type under parent, as $.CreatePanel does. The
   * game's $.CreatePanel throws on an undefined properties argument, so a
   * host forwarding all four arguments passes an object in its place.
   */
  create(
    type: string,
    parent: GuardPanel,
    id: string,
    properties?: Record<string, string>,
  ): GuardPanel
  /**
   * localize reads token against panel's dialog variables, as $.Localize
   * does. The panel is always given: the game's $.Localize throws on a
   * second argument that is not a panel, so a host forwarding both
   * arguments would throw on an absent one.
   */
  localize(token: string, panel: GuardPanel): string
  /** dispatch sends a Panorama event, as $.DispatchEvent does. */
  dispatch(event: string, ...values: unknown[]): void
}

/** Shown is one ability a row of the display names. */
type Shown = NonNullable<AbilityRow['abilities']>[number]

/** TabIcon is one icon of a Tab row with the parts the display writes on. */
interface TabIcon {
  readonly icon: GuardPanel
  readonly own: GuardPanel | null
  readonly ring: GuardPanel | null
  readonly pips: GuardPanel | null
}

/** TabRow is one row of Tab: its player's name and hero as shown, and its icons. */
interface TabRow {
  readonly row: GuardPanel
  readonly name: string
  readonly hero: string
  readonly icons: readonly (TabIcon | null)[]
}

/**
 * BarSlot is one slot of the ability bar: its icon, its read-only pips, and
 * its upgrade pips with each upgrade's part.
 */
interface BarSlot {
  readonly icon: GuardPanel
  readonly readOnly: GuardPanel | null
  readonly pips: GuardPanel | null
  readonly unlocks: readonly GuardPanel[]
}

/** AbilityDisplay draws the rows of the live screen's ability_display. */
export class AbilityDisplay {
  /** tab finds Tab's rows. */
  private readonly tab: Kept<TabRow[]>
  /**
   * bar finds the bar's slots. The game makes the pips some time after the
   * icons, so a slot without them is looked for again.
   */
  private readonly bar: Kept<BarSlot[]>

  /**
   * The display writes on hud's panels through host; now is the clock in
   * seconds; looks are kept for keep seconds; gate reports whether a hover
   * may open the game's ability window.
   */
  constructor(
    private readonly hud: GuardPanel,
    private readonly host: DisplayHost,
    now: () => number,
    keep: number,
    private readonly gate: () => boolean,
  ) {
    this.tab = new Kept(
      now,
      keep,
      (rows) =>
        rows.every(
          (tab) =>
            tab.row.IsValid() &&
            tab.icons.every((icon) => !icon || icon.own?.IsValid()),
        ),
      () => this.findTabRows(),
    )
    this.bar = new Kept(
      now,
      keep,
      (slots) =>
        slots.every((slot) => slot.icon.IsValid() && slot.pips?.IsValid()),
      () => this.findBarSlots(),
    )
  }

  /** draw makes Tab and the bar show rows. */
  draw(rows: readonly AbilityRow[]): void {
    // Dress each matched row's icons, and give back the rest.
    const tabs = this.tab.read()
    const matched = this.match(tabs, rows)
    tabs.forEach((tab, at) => {
      const shown = matched[at]
      tab.icons.forEach((icon, slot) => {
        if (!icon) return
        const ability = shown?.abilities?.[slot]
        if (ability?.ability) this.dress(icon, shown?.player ?? 0, ability)
        else undress(icon)
      })
    })

    // Draw the viewer's own row on the bar.
    const own = rows.find((row) => row.own)
    this.bar.read().forEach((slot, at) => {
      const ability = own?.abilities?.[at]
      for (const outfit of barOutfits(slot, ability?.upgrades ?? 0)) {
        if (ability?.ability) wear(outfit)
        else strip(outfit)
      }
    })
  }

  /**
   * match finds the display's row for each of Tab's: by the player's name,
   * then, for the rows left, by the hero's, which a bot's row shows in place
   * of a name. Each row of the display serves one Tab row, so two players of
   * a hero take one each.
   */
  private match(
    tabs: readonly TabRow[],
    rows: readonly AbilityRow[],
  ): (AbilityRow | undefined)[] {
    // Match by name first, then by hero, each row once.
    const left = new Set(rows)
    const take = (fits: (row: AbilityRow) => boolean) => {
      const row = [...left].find(fits)
      if (row) left.delete(row)
      return row
    }
    const named = tabs.map(({ name }) =>
      take((row) => !!row.name && row.name === name),
    )
    const heroes = new Map(
      rows.map((row) => [
        row,
        row.hero ? this.host.localize(`#${row.hero}`, this.hud) : '',
      ]),
    )
    return tabs.map(
      ({ hero }, at) =>
        named[at] ?? take((row) => hero !== '' && heroes.get(row) === hero),
    )
  }

  /** restore gives Tab's icons and the bar back to the game, whichever guard drew them. */
  restore(): void {
    // Look afresh, so panels an earlier guard drew are found too.
    this.tab.forget()
    this.bar.forget()
    for (const tab of this.tab.read())
      for (const icon of tab.icons) if (icon) undress(icon)
    for (const slot of this.bar.read()) barOutfits(slot, 0).forEach(strip)
  }

  /**
   * dress lays ability over a Tab icon of player's row: its picture over the
   * game's, its ring and read-only pips by its upgrades, and a cover whose
   * hover opens the game's window for ability as player's hero holds it.
   */
  private dress(
    icon: TabIcon,
    player: number,
    { ability = 0, image = '', upgrades = 0 }: Shown,
  ): void {
    // Mark what the icon wears, then lay the picture beside the game's,
    // hiding the game's while one is named.
    mark(icon.icon, `${ability} ${player} ${upgrades} ${image}`)
    const parent = icon.own?.GetParent()
    let picture = icon.icon.FindChildTraverse(DISPLAY_IMAGE)
    if (!picture && parent) {
      picture = this.host.create('Image', parent, DISPLAY_IMAGE, {
        class: 'ability_image',
        scaling: 'stretch-to-fit-preserve-aspect',
      })
      picture.hittest = false
      picture.visible = false
    }
    if (picture && mark(picture, image)) {
      picture.SetImage(image)
      picture.visible = image !== ''
      if (icon.own) icon.own.style.opacity = image !== '' ? '0' : null
    }

    // Cover the icon, so the hover is the display's wherever it rests.
    const cover =
      icon.icon.FindChildTraverse(DISPLAY_COVER) ?? this.cover(icon.icon)
    cover.SetAttributeString(ABILITY, String(ability))
    cover.SetAttributeString(PLAYER, String(player))

    // Draw the ring and the read-only pips by the upgrades.
    tabOutfits(icon, upgrades).forEach(wear)
  }

  /**
   * cover makes the panel that takes the hover of icon, and silences the
   * icon's own, which would open the game's window for the hero's own ability.
   */
  private cover(icon: GuardPanel): GuardPanel {
    // Fill the icon outside its layout.
    const cover = this.host.create('Panel', icon, DISPLAY_COVER, {})
    cover.style.width = '100%'
    cover.style.height = '100%'
    cover.style.ignoreParentFlow = 'true'

    // Open the window for the ability the cover names when the hover comes.
    const value = (name: string) => Number(cover.GetAttributeString(name, '0'))
    cover.SetPanelEvent('onmouseover', () => {
      if (!this.gate()) return
      this.host.dispatch(
        'CitadelShowAbilityDetailsTooltip',
        icon,
        value(ABILITY),
        value(PLAYER),
      )
    })
    cover.SetPanelEvent('onmouseout', () => {
      this.host.dispatch('CitadelHideAbilityDetailsTooltip', icon)
    })
    icon.SetPanelEvent('onmouseover', () => {})
    return cover
  }

  /** findTabRows returns Tab's rows. */
  private findTabRows(): TabRow[] {
    // Find the top bar's teams by their type, then each team's player rows.
    const top = this.hud.FindChildTraverse('TopBar')
    const teams = top
      ? inOrder(
          top,
          ROW_DEPTH,
          (panel) => panel.paneltype === 'CitadelHudTopBarTeam',
        )
      : []
    const rows = teams.flatMap((team) =>
      inOrder(
        team,
        ROW_DEPTH,
        (panel) => panel.paneltype === 'CitadelHudTopBarPlayer',
      ),
    )

    // Read each row's names and the parts of its icons.
    return rows.map((row) => {
      const box = row.FindChildTraverse('PlayerAbilitiesContainer')
      return {
        row,
        name: this.variable(row, 'player_name'),
        hero: this.variable(row, 'hero_name'),
        icons: ICONS.map((id) => {
          const icon = box?.FindChildTraverse(id)
          return icon
            ? {
                icon,
                own: icon.FindChildTraverse('ability_image'),
                ring: firstWithClass(icon, 'ability_ring'),
                pips: icon.FindChildTraverse('ReadOnlyPipsContainer'),
              }
            : null
        }),
      }
    })
  }

  /** variable reads a dialog variable of panel, or '' when it has none. */
  private variable(panel: GuardPanel, name: string): string {
    const value = this.host.localize(`{s:${name}}`, panel)
    return value.includes('{s:') ? '' : value
  }

  /** findBarSlots returns the bar's slots. */
  private findBarSlots(): BarSlot[] {
    const rows = barPipRows(this.hud)
    return barIcons(this.hud).map((icon) => {
      const pips = pipsOf(icon, rows)
      return {
        icon,
        readOnly: icon.FindChildTraverse('ReadOnlyPipsContainer'),
        pips,
        unlocks: TIERS.flatMap(
          (tier) => pips?.FindChildTraverse(`AbilityUnlock${tier}`) ?? [],
        ),
      }
    })
  }
}

/** Write is one style the display sets, on a panel the game may lack. */
type Write = readonly [GuardPanel | null, name: string, value: string]

/**
 * Outfit is what the display writes together: the writes, the panel that
 * carries their mark and the value the mark holds. Drawing sets each write and
 * a restore clears the same ones, so neither can miss a style of the other's.
 */
interface Outfit {
  readonly on: GuardPanel | null
  readonly value: string
  /** writes searches the game's panels, so it runs only on a change. */
  readonly writes: () => readonly Write[]
}

/** wear draws outfit unless its panel's mark holds its value. */
function wear({ on, value, writes }: Outfit): void {
  if (!on || !mark(on, value)) return
  for (const [panel, name, style] of writes()) {
    if (panel) panel.style[name] = style
  }
}

/** strip gives each style of a marked outfit back to the game. */
function strip({ on, writes }: Outfit): void {
  if (!on || !unmark(on)) return
  for (const [panel, name] of writes()) {
    if (!panel) continue
    if (name === 'visibility') clearVisibility(panel)
    else panel.style[name] = null
  }
}

/** undress gives a dressed Tab icon back to the game. */
function undress(icon: TabIcon): void {
  // Delete the display's own panels and give the icon its hover back.
  if (!unmark(icon.icon)) return
  for (const id of [DISPLAY_IMAGE, DISPLAY_COVER]) {
    icon.icon.FindChildTraverse(id)?.DeleteAsync(0)
  }
  icon.icon.ClearPanelEvent('onmouseover')

  // Give back the game's picture and every style.
  if (icon.own) icon.own.style.opacity = null
  tabOutfits(icon, 0).forEach(strip)
}

/** tabOutfits is what upgrades draw on a Tab icon beside its picture. */
function tabOutfits({ ring, pips }: TabIcon, upgrades: number): Outfit[] {
  return [
    {
      on: ring,
      value: String(upgrades),
      writes: () => [[ring, 'visibility', shownIf(tierOf(upgrades) > 0)]],
    },
    readOnlyPips(pips, upgrades),
  ]
}

/** readOnlyPips colors an icon's read-only pips; Pip1 is the first upgrade. */
function readOnlyPips(box: GuardPanel | null, upgrades: number): Outfit {
  return {
    on: box,
    value: String(upgrades),
    writes: () =>
      TIERS.map((tier) => [
        box!.FindChildTraverse(`Pip${tier}`),
        'backgroundColor',
        pipColor(upgrades, tier),
      ]),
  }
}

/**
 * barOutfits is what upgrades draw on a bar slot: the frame, ring and cooldown
 * shade of the tier, the read-only pips, and the upgrade pips drawn flat,
 * without the game's cost, flash and train button, which follow its own idea
 * of the upgrades.
 */
function barOutfits(
  { icon, readOnly, pips, unlocks }: BarSlot,
  upgrades: number,
): Outfit[] {
  // An ability with a sub-ability makes room for it in its frame.
  const tier = tierOf(upgrades)
  const withSub = icon.BHasClass('hasSubAbility')
  const frame =
    tier >= 2
      ? `ability_frame_passive_${tier}`
      : `ability_frame_passive_${withSub ? 'withsub_' : ''}0`
  const slot: Outfit = {
    on: icon,
    value: `${tier}${withSub ? ' sub' : ''}`,
    writes: () => [
      [
        firstWithClass(icon, 'ability_bg'),
        'backgroundImage',
        `url("${FRAMES}${frame}_psd.vtex")`,
      ],
      [firstWithClass(icon, 'ability_ring'), 'visibility', shownIf(tier > 0)],
      [
        icon.FindChildTraverse('cooldown_mask'),
        'opacityMask',
        `url("${FRAMES}ability_frame_${tier}.vsvg")`,
      ],
    ],
  }

  // Show the pips in place of the train button, whatever the game takes.
  const row = () => pips!.FindChildTraverse('AbilityUpgradePips')
  const train: Outfit = {
    on: pips,
    value: 'drawn',
    writes: () => [
      [pips!.FindChildTraverse('TrainButton'), 'visibility', 'collapse'],
      [pips!.FindChildTraverse('LockedMsg'), 'visibility', 'collapse'],
      [row(), 'visibility', 'visible'],
      [row(), 'opacity', '1'],
    ],
  }
  return [
    slot,
    readOnlyPips(readOnly, upgrades),
    train,
    ...unlocks.map((unlock, at) => flatPip(unlock, upgrades, at + 1)),
  ]
}

/**
 * flatPip draws one upgrade of the bar's pips flat in the read-only pips'
 * colors, lit once bought, without the game's wash, flash and cost.
 */
function flatPip(unlock: GuardPanel, upgrades: number, tier: number): Outfit {
  return {
    on: unlock,
    value: String(upgrades),
    writes: () => {
      const pip = firstWithClass(unlock, 'abilityLevelPip')
      return [
        [unlock, 'backgroundColor', NO_WASH],
        [unlock, 'opacity', '1'],
        [firstWithClass(unlock, 'upgradeReadyFlash'), 'opacity', '0'],
        ...Object.entries(PIP_LOOK).map(([name, value]): Write => [
          pip,
          name,
          value,
        ]),
        [pip, 'backgroundColor', pipColor(upgrades, tier)],
        [
          firstWithClass(unlock, 'abilityUpgradeCostLabel'),
          'visibility',
          'collapse',
        ],
      ]
    },
  }
}

/** PIP_LOOK draws a bar pip as a flat outlined bar, before its color. */
const PIP_LOOK = {
  backgroundImage: 'none',
  washColor: NO_WASH,
  opacity: '1',
  width: '18px',
  height: '6px',
  borderRadius: '2px',
  border: '1px solid #00000099',
}

/** shownIf is the visibility of a panel that shows only when shown. */
function shownIf(shown: boolean): string {
  return shown ? 'visible' : 'collapse'
}

/** pipColor is tier's pip color: lit once upgrades holds it. */
function pipColor(upgrades: number, tier: number): string {
  return bought(upgrades, tier) ? PIP_ON : PIP_OFF
}

/** mark records value as drawn on panel, reporting whether it changed. */
function mark(panel: GuardPanel, value: string): boolean {
  if (panel.GetAttributeString(DRAWN_MARK, '') === value) return false
  panel.SetAttributeString(DRAWN_MARK, value)
  return true
}

/** unmark drops panel's drawn mark, reporting whether it had one. */
function unmark(panel: GuardPanel): boolean {
  if (panel.GetAttributeString(DRAWN_MARK, '') === '') return false
  panel.SetAttributeString(DRAWN_MARK, '')
  return true
}

/** bought reports whether upgrades holds tier. */
function bought(upgrades: number, tier: number): boolean {
  return (upgrades & (1 << tier)) !== 0
}

/** tierOf counts the upgrades bought after the unlock. */
function tierOf(upgrades: number): number {
  return TIERS.filter((tier) => bought(upgrades, tier)).length
}

/** firstWithClass returns the first panel under root with class name. */
function firstWithClass(root: GuardPanel, name: string): GuardPanel | null {
  return inOrder(root, BAR_DEPTH, (panel) => panel.BHasClass(name))[0] ?? null
}

/** barIcons returns the ability bar's icons under hud in slot order, by their ids. */
export function barIcons(hud: GuardPanel): GuardPanel[] {
  const signature = hud.FindChildTraverse('hud_signature')
  return signature
    ? inOrder(signature, BAR_DEPTH, (panel) =>
        /^slot_signature_[1-4]$/.test(panel.id),
      ).sort((a, b) => (a.id < b.id ? -1 : 1))
    : []
}

/**
 * inOrder returns the panels under root, at most depth levels down, that
 * wanted takes, in the order they sit, without looking inside them.
 */
export function inOrder(
  root: GuardPanel,
  depth: number,
  wanted: (panel: GuardPanel) => boolean,
): GuardPanel[] {
  const found: GuardPanel[] = []
  const walk = (panel: GuardPanel, levels: number) => {
    for (const child of childrenOf(panel)) {
      if (wanted(child)) found.push(child)
      else if (levels > 0) walk(child, levels - 1)
    }
  }
  walk(root, depth)
  return found
}

/** isPips reports whether panel is a row of upgrade pips. */
function isPips(panel: GuardPanel): boolean {
  return panel.paneltype === 'CitadelHudAbilityUpgradePips'
}

/** barPipRows returns every row of upgrade pips under the bar, in the order they sit. */
export function barPipRows(hud: GuardPanel): GuardPanel[] {
  const signature = hud.FindChildTraverse('hud_signature')
  return signature ? inOrder(signature, BAR_DEPTH, isPips) : []
}

/**
 * pipsOf returns the upgrade pips of a bar icon: the row inside it, the one
 * row beside it, or else its slot's row among rows, the bar's rows in the
 * order they sit. The game makes the rows apart from the icons and hides
 * them, so where they sit, not their place on screen, tells their slot.
 */
export function pipsOf(
  icon: GuardPanel,
  rows: readonly GuardPanel[],
): GuardPanel | null {
  // Look inside the icon first, then beside it, then by slot.
  const inside = inOrder(icon, BAR_DEPTH, isPips)
  if (inside.length !== 0) return inside[0]!
  const parent = icon.GetParent()
  const beside = parent ? inOrder(parent, BAR_DEPTH, isPips) : []
  if (beside.length === 1) return beside[0]!
  return rows[Number(icon.id.slice(-1)) - 1] ?? null
}
