// Tab's rows: each player's name, hero and four ability icons, and the
// abilities the display lays over them.

import type { AbilityRow } from '../../../src/wasm/ui/ui.pb.js'
import { Kept } from './kept.js'
import { firstWithClass, type GuardPanel, inOrder } from './panel.js'
import {
  clearReadOnlyPips,
  DRAWN_MARK,
  drawReadOnlyPips,
  mark,
  tierOf,
  unmark,
} from './pips.js'
import { clearVisibility } from './visibility.js'

/** ROW_DEPTH bounds how deep under a top bar team its player rows are looked for. */
const ROW_DEPTH = 6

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

/** ABILITY and PLAYER name the cover's attributes its hover reads. */
const ABILITY = 'modlock_ability'
const PLAYER = 'modlock_player'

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

/** Tab draws the ability display's rows on Tab. */
export class Tab {
  /** rows keeps Tab's rows between looks. */
  private readonly rows: Kept<TabRow[]>

  /**
   * Tab writes on hud's panels through host; now is the clock in seconds;
   * looks are kept for keep seconds; gate reports whether a hover may open the
   * game's ability window.
   */
  constructor(
    private readonly hud: GuardPanel,
    private readonly host: DisplayHost,
    now: () => number,
    keep: number,
    private readonly gate: () => boolean,
  ) {
    this.rows = new Kept(now, keep, isWhole, () => this.look())
  }

  /**
   * draw dresses the icons of each row of Tab that rows match, and gives back
   * the rest.
   */
  draw(rows: readonly AbilityRow[]): void {
    const tabs = this.rows.get()
    const matched = this.match(tabs, rows)
    for (const [at, tab] of tabs.entries()) {
      const shown = matched[at]
      for (const [slot, icon] of tab.icons.entries()) {
        const ability = shown?.abilities?.[slot]
        if (!icon) continue
        if (shown && ability?.ability) {
          this.dress(icon, shown.player ?? 0, ability.ability, ability)
        } else {
          undress(icon)
        }
      }
    }
  }

  /** restore gives Tab's icons back to the game, whichever guard drew them. */
  restore(): void {
    // Look afresh, so panels an earlier guard drew are found too.
    this.rows.forget()
    for (const tab of this.rows.get()) {
      for (const icon of tab.icons) if (icon) undress(icon)
    }
  }

  /**
   * match returns the display's row that each of Tab's rows shows: by the
   * player's name, then, among the rows left, by the hero's, which a bot's row
   * shows in place of a name. Each row of the display serves one of Tab's, so
   * two players of a hero take one each.
   */
  private match(
    tabs: readonly TabRow[],
    rows: readonly AbilityRow[],
  ): (AbilityRow | undefined)[] {
    // Take each row at most once.
    const left = new Set(rows)
    const take = (wanted: (row: AbilityRow) => boolean) => {
      const row = [...left].find(wanted)
      if (row) left.delete(row)
      return row
    }

    // Names go first, so a player never loses a row to a bot of the same hero.
    const named = tabs.map((tab) =>
      take((row) => !!row.name && row.name === tab.name),
    )
    const heroes = new Map(
      rows.map((row) => [
        row,
        row.hero ? this.host.localize(`#${row.hero}`, this.hud) : '',
      ]),
    )
    return tabs.map(
      (tab, at) =>
        named[at] ??
        (tab.hero === ''
          ? undefined
          : take((row) => heroes.get(row) === tab.hero)),
    )
  }

  /**
   * dress lays ability over a Tab icon of player's row: its picture over the
   * game's, its ring and read-only pips by its upgrades, and a cover whose
   * hover opens the game's window for ability as player's hero holds it.
   */
  private dress(
    icon: TabIcon,
    player: number,
    id: number,
    ability: NonNullable<AbilityRow['abilities']>[number],
  ): void {
    // Mark what the icon wears, then draw its parts.
    const image = ability.image ?? ''
    const upgrades = ability.upgrades ?? 0
    mark(icon.icon, `${id} ${player} ${upgrades} ${image}`)
    this.picture(icon, image)
    this.cover(icon.icon, player, id)

    // Draw the ring and the read-only pips by the upgrades.
    if (icon.ring && mark(icon.ring, String(upgrades))) {
      icon.ring.style.visibility = tierOf(upgrades) > 0 ? 'visible' : 'collapse'
    }
    drawReadOnlyPips(icon.pips, upgrades)
  }

  /**
   * picture lays image beside the game's picture of a Tab icon, and hides the
   * game's while image names one.
   */
  private picture(icon: TabIcon, image: string): void {
    // Make the display's picture the first time.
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

    // Show the image once it changes.
    if (picture && picture.GetAttributeString(DRAWN_MARK, '') !== image) {
      picture.SetAttributeString(DRAWN_MARK, image)
      picture.SetImage(image)
      picture.visible = image !== ''
      if (icon.own) icon.own.style.opacity = image !== '' ? '0' : null
    }
  }

  /**
   * cover lays a panel over a whole Tab icon, so the hover is the display's
   * wherever it rests, and opens the game's window for ability id as player's
   * hero holds it.
   */
  private cover(icon: GuardPanel, player: number, id: number): void {
    // Make the cover the first time.
    let cover = icon.FindChildTraverse(DISPLAY_COVER)
    if (!cover) {
      cover = this.host.create('Panel', icon, DISPLAY_COVER, {})
      cover.style.width = '100%'
      cover.style.height = '100%'
      cover.style.ignoreParentFlow = 'true'
      const covering = cover
      cover.SetPanelEvent('onmouseover', () => {
        if (!this.gate()) return
        this.host.dispatch(
          'CitadelShowAbilityDetailsTooltip',
          icon,
          Number(covering.GetAttributeString(ABILITY, '0')),
          Number(covering.GetAttributeString(PLAYER, '0')),
        )
      })
      cover.SetPanelEvent('onmouseout', () => {
        this.host.dispatch('CitadelHideAbilityDetailsTooltip', icon)
      })

      // Silence the icon's own hover, which would open the game's window for
      // the hero's own ability over the cover's.
      icon.SetPanelEvent('onmouseover', () => {})
    }

    // Name what its hover opens.
    cover.SetAttributeString(ABILITY, String(id))
    cover.SetAttributeString(PLAYER, String(player))
  }

  /** look finds the top bar's teams by their type, then each team's player rows. */
  private look(): TabRow[] {
    const top = this.hud.FindChildTraverse('TopBar')
    const ofType = (root: GuardPanel, type: string) =>
      inOrder(root, ROW_DEPTH, (panel) => panel.paneltype === type)
    const teams = top ? ofType(top, 'CitadelHudTopBarTeam') : []
    return teams
      .flatMap((team) => ofType(team, 'CitadelHudTopBarPlayer'))
      .map((row) => {
        const box = row.FindChildTraverse('PlayerAbilitiesContainer')
        return {
          row,
          name: this.variable(row, 'player_name'),
          hero: this.variable(row, 'hero_name'),
          icons: ICONS.map((id) => tabIcon(box?.FindChildTraverse(id))),
        }
      })
  }

  /** variable reads a dialog variable of panel, or '' when it has none. */
  private variable(panel: GuardPanel, name: string): string {
    const value = this.host.localize(`{s:${name}}`, panel)
    return value.includes('{s:') ? '' : value
  }
}

/** isWhole reports whether the game still holds every panel of rows. */
function isWhole(rows: readonly TabRow[]): boolean {
  return rows.every(
    (tab) =>
      tab.row.IsValid() &&
      tab.icons.every((icon) => !icon || icon.own?.IsValid()),
  )
}

/** tabIcon finds the parts of one of a Tab row's icons, if the row has it. */
function tabIcon(icon: GuardPanel | null | undefined): TabIcon | null {
  if (!icon) return null
  return {
    icon,
    own: icon.FindChildTraverse('ability_image'),
    ring: firstWithClass(icon, 'ability_ring'),
    pips: icon.FindChildTraverse('ReadOnlyPipsContainer'),
  }
}

/** undress gives a Tab icon back to the game. */
function undress(icon: TabIcon): void {
  // Undress only a dressed icon: delete the display's own panels, give the
  // icon its hover back, then clear the styles it marked.
  if (!unmark(icon.icon)) return
  for (const id of [DISPLAY_IMAGE, DISPLAY_COVER]) {
    const panel = icon.icon.FindChildTraverse(id)
    if (panel) panel.DeleteAsync(0)
  }
  icon.icon.ClearPanelEvent('onmouseover')
  if (icon.own) icon.own.style.opacity = null
  if (icon.ring && unmark(icon.ring)) clearVisibility(icon.ring)
  clearReadOnlyPips(icon.pips)
}
