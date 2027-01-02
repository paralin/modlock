// Top bar customizations: automatic width expansion when a team holds more than
// six players so the 7th portrait clears the team souls readout, plus optional
// custom portraits and corner badges per player. Every write is marked so a
// restore returns the top bar to the game cleanly.

import type { TopBarBadge, TopBarPlayer } from '../../../src/wasm/ui/ui.pb.js'
import { Kept } from './kept.js'
import { firstWithClass, type GuardPanel, inOrder, rgbaColor } from './panel.js'
import { DRAWN_MARK, mark, unmark } from './pips.js'
import type { DisplayHost } from './tab.js'

/** TOPBAR_LAYOUT_MARK marks top-bar containers widened for >6 players per team. */
export const TOPBAR_LAYOUT_MARK = 'modlock_topbar_layout'

/** PORTRAIT_IMAGE_ID names the custom portrait overlay inside HeroIconContainer. */
export const PORTRAIT_IMAGE_ID = 'ModlockPortraitImage'

/** PORTRAIT_BADGE_ID names the corner badge overlay inside HeroImageArea. */
export const PORTRAIT_BADGE_ID = 'ModlockPortraitBadge'

/** BADGE_IMAGE_ID and BADGE_TEXT_ID name the badge's icon and text children. */
const BADGE_IMAGE_ID = 'ModlockBadgeImage'
const BADGE_TEXT_ID = 'ModlockBadgeText'

/** ROW_DEPTH bounds how deep under TopBar teams and player rows sit. */
const ROW_DEPTH = 6

/** STOCK_TEAM_SLOTS is the player count stock top-bar CSS sizes for. */
const STOCK_TEAM_SLOTS = 6

/** TopBarRow holds one top-bar player panel and the subpanels we customize. */
interface TopBarRow {
  readonly row: GuardPanel
  readonly name: string
  readonly hero: string
  readonly area: GuardPanel | null
  readonly iconContainer: GuardPanel | null
  readonly badge: GuardPanel | null
}

/** TopBarHud manages top-bar >6-player sizing, custom portraits and badges. */
export class TopBarHud {
  /** rows caches the top bar's player panels between looks. */
  private readonly rows: Kept<TopBarRow[]>

  constructor(
    private readonly hud: GuardPanel,
    private readonly host: DisplayHost,
    now: () => number,
    keep: number,
  ) {
    this.rows = new Kept(
      now,
      keep,
      (rows) => rows.every((row) => row.row.IsValid()),
      () => this.look(),
    )
  }

  /**
   * draw widens the top bar whenever a team has more than six players and
   * applies custom portraits and badges to matching rows. Reports whether any
   * top-bar customization is currently active.
   */
  draw(entries: readonly TopBarPlayer[]): boolean {
    // Expand the top bar for >6 players per team before dressing portraits.
    const widened = this.syncWidth()
    const rows = this.rows.get()
    const matched = this.match(rows, entries)

    // Apply matching portrait and badge overrides, restoring unmatched rows.
    for (const [at, row] of rows.entries()) {
      const entry = matched[at]
      if (entry && (entry.portrait || entryBadges(entry).length > 0)) {
        this.dress(row, entry)
      } else {
        undressRow(row)
      }
    }
    return widened || entries.length > 0
  }

  /** restore removes all top-bar overrides and restores stock widths. */
  restore(): void {
    this.restoreWidth()
    this.rows.forget()
    for (const row of this.rows.get()) undressRow(row)
  }

  /**
   * syncWidth widens #TeamsContainer and each CitadelHudTopBarTeam when any
   * team holds more than six players so portraits never cover .TeamNetworth.
   */
  private syncWidth(): boolean {
    // Find the top bar's teams container and both team panels.
    const topBar = this.hud.FindChildTraverse('TopBar')
    if (!topBar) return false
    const container = topBar.FindChildTraverse('TeamsContainer')
    const teams = inOrder(
      container ?? topBar,
      ROW_DEPTH,
      (panel) => panel.paneltype === 'CitadelHudTopBarTeam',
    )
    if (teams.length === 0) return false

    // Count the largest team's player panels.
    let maxPlayers = 0
    for (const team of teams) {
      const count = inOrder(
        team,
        ROW_DEPTH,
        (panel) => panel.paneltype === 'CitadelHudTopBarPlayer',
      ).length
      if (count > maxPlayers) maxPlayers = count
    }
    if (maxPlayers <= STOCK_TEAM_SLOTS) {
      this.restoreWidth()
      return false
    }

    // Compute the extra width needed to clear TeamNetworth in the center.
    const wide =
      this.hud.BHasClass('showNewTopbar') || topBar.BHasClass('showNewTopbar')
    const slotWidth = wide ? 100 : 88
    const baseTeam = wide ? 600 : 528
    const baseContainer = wide ? 1400 : 1260
    const extra = (maxPlayers - STOCK_TEAM_SLOTS) * slotWidth

    // Apply the widened sizes to the container and both team panels.
    const teamWidth = `${baseTeam + extra}px`
    const containerWidth = `${baseContainer + 2 * extra}px`
    if (container) {
      setWidth(container, containerWidth)
    }
    for (const team of teams) {
      setWidth(team, teamWidth)
    }
    return true
  }

  /** restoreWidth clears any width override previously applied to the top bar. */
  private restoreWidth(): void {
    // Clear the container width override if present.
    const topBar = this.hud.FindChildTraverse('TopBar')
    if (!topBar) return
    const container = topBar.FindChildTraverse('TeamsContainer')
    if (container) clearWidth(container)

    // Clear each team's width override.
    const teams = inOrder(
      container ?? topBar,
      ROW_DEPTH,
      (panel) => panel.paneltype === 'CitadelHudTopBarTeam',
    )
    for (const team of teams) clearWidth(team)
  }

  /**
   * match pairs each top-bar row with at most one entry: by player name first,
   * then by localized hero name for bots.
   */
  private match(
    rows: readonly TopBarRow[],
    entries: readonly TopBarPlayer[],
  ): (TopBarPlayer | undefined)[] {
    // Track unclaimed entries so each override matches at most one row.
    if (entries.length === 0) return rows.map(() => undefined)
    const left = new Set(entries)
    const take = (wanted: (entry: TopBarPlayer) => boolean) => {
      const found = [...left].find(wanted)
      if (found) left.delete(found)
      return found
    }

    // Match named players first so bots of the same hero never steal a row.
    const named = rows.map((row) =>
      take((entry) => !!entry.name && entry.name === row.name),
    )
    const heroes = new Map(
      entries.map((entry) => [
        entry,
        entry.hero ? this.host.localize(`#${entry.hero}`, this.hud) : '',
      ]),
    )
    return rows.map(
      (row, at) =>
        named[at] ??
        (row.hero === ''
          ? undefined
          : take((entry) => heroes.get(entry) === row.hero)),
    )
  }

  /** dress applies entry's portrait and badge overrides onto row. */
  private dress(row: TopBarRow, entry: TopBarPlayer): void {
    // Record a combined fingerprint so unchanged ticks do no DOM writes.
    const portrait = entry.portrait ?? ''
    const badges = entryBadges(entry)
    const badgeKey = badges
      .map(
        (badge) =>
          `${badge.image ?? ''}:${badge.color ?? 0}:${badge.text ?? ''}:${badge.size ?? 0}`,
      )
      .join(',')
    if (!mark(row.row, `${portrait}|${badgeKey}`)) return

    // Apply or clear the custom portrait overlay over HeroBadge.
    this.drawPortrait(row, portrait)

    // Apply or clear the corner badge strip inside HeroImageArea.
    if (badges.length > 0) {
      this.drawBadges(row, badges)
    } else {
      clearBadge(row)
    }
  }

  /** drawPortrait lays portrait over #HeroBadge or restores the stock portrait. */
  private drawPortrait(row: TopBarRow, portrait: string): void {
    // Remove the overlay and restore stock opacity when no portrait is set.
    const parent = row.iconContainer ?? row.area
    const existing = row.row.FindChildTraverse(PORTRAIT_IMAGE_ID)
    if (portrait === '') {
      if (existing) existing.DeleteAsync(0)
      if (row.badge) row.badge.style.opacity = null
      return
    }
    if (!parent) return

    // Create or update the custom portrait overlay above HeroBadge.
    const img =
      existing ??
      this.host.create('Image', parent, PORTRAIT_IMAGE_ID, {
        scaling: 'stretch-to-fit-preserve-aspect',
      })
    img.hittest = false
    img.visible = true
    img.style.width = '100%'
    img.style.height = '100%'
    img.style.ignoreParentFlow = 'true'
    img.SetImage(portrait)
    if (row.badge) row.badge.style.opacity = '0'
  }

  /** drawBadges draws one or more badges side-by-side at HeroImageArea's corner. */
  private drawBadges(row: TopBarRow, badges: readonly TopBarBadge[]): void {
    // Create the corner badge strip container once per portrait row.
    const host = row.area ?? row.row
    let strip = row.row.FindChildTraverse(PORTRAIT_BADGE_ID)
    if (!strip) {
      strip = this.host.create('Panel', host, PORTRAIT_BADGE_ID, {})
      strip.hittest = false
      strip.style.ignoreParentFlow = 'true'
      strip.style.horizontalAlign = 'right'
      strip.style.verticalAlign = 'top'
      strip.style.flowChildren = 'right'
      strip.style.zIndex = '20'
    }

    // Render each badge slot in order, reusing existing panels.
    for (const [index, badge] of badges.entries()) {
      const slotId = `${PORTRAIT_BADGE_ID}_${index}`
      let box = strip.FindChild(slotId)
      if (!box) {
        box = this.host.create('Panel', strip, slotId, {})
        box.hittest = false
      }
      box.style.marginLeft = index > 0 ? '2px' : null
      this.drawOneBadge(box, badge)
    }

    // Remove extra badge slots left over from a longer previous list.
    for (let index = badges.length; index < 8; index++) {
      const extra = strip.FindChild(`${PORTRAIT_BADGE_ID}_${index}`)
      if (extra) extra.DeleteAsync(0)
    }
  }

  /** drawOneBadge renders one TopBarBadge inside its slot panel. */
  private drawOneBadge(box: GuardPanel, badge: TopBarBadge): void {
    // Resolve badge sizing, color, icon and text.
    const size = Math.min(40, Math.max(8, badge.size || 20))
    const rgba = badge.color ? rgbaColor(badge.color) : ''
    const image = badge.image ?? ''
    const text = badge.text ?? ''
    box.style.flowChildren = image !== '' && text !== '' ? 'right' : null

    // Render either an icon, a pill with text, or a solid dot.
    const existingImg = box.FindChild(BADGE_IMAGE_ID)
    if (image !== '') {
      const img =
        existingImg ??
        this.host.create('Image', box, BADGE_IMAGE_ID, {
          scaling: 'stretch-to-fit-preserve-aspect',
        })
      img.hittest = false
      img.style.width = `${size}px`
      img.style.height = `${size}px`
      img.SetImage(image)
      img.style.washColor = rgba || null
    } else if (existingImg) {
      existingImg.DeleteAsync(0)
    }

    // Render the badge's short text label when set.
    const existingText = box.FindChild(BADGE_TEXT_ID)
    if (text !== '') {
      const label =
        existingText ?? this.host.create('Label', box, BADGE_TEXT_ID, {})
      label.hittest = false
      label.text = text
      label.style.fontSize = `${Math.max(10, Math.round(size * 0.65))}px`
      label.style.color = '#ffffff'
      label.style.fontWeight = 'bold'
      label.style.verticalAlign = 'center'
    } else if (existingText) {
      existingText.DeleteAsync(0)
    }

    // Style the container pill or circular dot when no standalone icon fills it.
    if (image === '' && text === '') {
      box.style.width = `${size}px`
      box.style.height = `${size}px`
      box.style.borderRadius = '50%'
      box.style.padding = null
      box.style.backgroundColor = rgba || 'rgba(255, 255, 255, 1.000)'
    } else if (image === '' && text !== '') {
      box.style.width = null
      box.style.height = null
      box.style.borderRadius = '4px'
      box.style.padding = '1px 4px'
      box.style.backgroundColor = rgba || 'rgba(220, 60, 40, 0.920)'
    } else {
      box.style.width = null
      box.style.height = null
      box.style.borderRadius = null
      box.style.padding = null
      box.style.backgroundColor = null
    }
  }

  /** look finds every player panel currently mounted in the top bar. */
  private look(): TopBarRow[] {
    const topBar = this.hud.FindChildTraverse('TopBar')
    if (!topBar) return []
    const teams = inOrder(
      topBar,
      ROW_DEPTH,
      (panel) => panel.paneltype === 'CitadelHudTopBarTeam',
    )
    return teams
      .flatMap((team) =>
        inOrder(
          team,
          ROW_DEPTH,
          (panel) => panel.paneltype === 'CitadelHudTopBarPlayer',
        ),
      )
      .map((row) => ({
        row,
        name: this.variable(row, 'player_name'),
        hero: this.variable(row, 'hero_name'),
        area: row.FindChildTraverse('HeroImageArea'),
        iconContainer: firstWithClass(row, 'HeroIconContainer'),
        badge: row.FindChildTraverse('HeroBadge'),
      }))
  }

  /** variable reads a dialog variable of panel, or '' when unset. */
  private variable(panel: GuardPanel, name: string): string {
    const value = this.host.localize(`{s:${name}}`, panel)
    return value.includes('{s:') ? '' : value
  }
}

/** hasBadgeContent reports whether badge specifies an icon, text or color. */
function hasBadgeContent(badge: TopBarBadge): boolean {
  return Boolean(badge.image || badge.text || badge.color)
}

/** entryBadges returns all non-empty badges configured for one top-bar row. */
function entryBadges(entry: TopBarPlayer): TopBarBadge[] {
  const list: TopBarBadge[] = []
  if (entry.badge && hasBadgeContent(entry.badge)) list.push(entry.badge)
  for (const badge of entry.badges ?? []) {
    if (hasBadgeContent(badge)) list.push(badge)
  }
  return list
}

/** setWidth writes width on panel and marks it for clean restoration. */
function setWidth(panel: GuardPanel, width: string): void {
  if (panel.GetAttributeString(TOPBAR_LAYOUT_MARK, '') === width) return
  panel.SetAttributeString(TOPBAR_LAYOUT_MARK, width)
  panel.style.width = width
}

/** clearWidth clears a marked width override from panel. */
function clearWidth(panel: GuardPanel): void {
  if (panel.GetAttributeString(TOPBAR_LAYOUT_MARK, '') === '') return
  panel.SetAttributeString(TOPBAR_LAYOUT_MARK, '')
  panel.style.width = null
}

/** clearBadge deletes the badge panel on row if present. */
function clearBadge(row: TopBarRow): void {
  const badge = row.row.FindChildTraverse(PORTRAIT_BADGE_ID)
  if (badge) badge.DeleteAsync(0)
}

/** undressRow restores row's portrait and removes any custom badge. */
function undressRow(row: TopBarRow): void {
  // Remove custom overlays and restore the stock HeroBadge opacity.
  if (!unmark(row.row)) return
  const portrait = row.row.FindChildTraverse(PORTRAIT_IMAGE_ID)
  if (portrait) portrait.DeleteAsync(0)
  clearBadge(row)
  if (row.badge) row.badge.style.opacity = null
  row.row.SetAttributeString(DRAWN_MARK, '')
}
