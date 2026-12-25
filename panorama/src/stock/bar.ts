// The player's own ability bar: its slots, and the upgrades the display draws
// on them.

import type { AbilityRow } from '../../../src/wasm/ui/ui.pb.js'
import { clearVisibility } from './visibility.js'
import { Kept } from './kept.js'
import { firstWithClass, type GuardPanel, inOrder } from './panel.js'
import {
  bought,
  clearReadOnlyPips,
  drawReadOnlyPips,
  mark,
  PIP_OFF,
  PIP_ON,
  tierOf,
  unmark,
} from './pips.js'

/**
 * BAR_DEPTH bounds how deep under hud_signature the bar's icons and pips are
 * looked for.
 */
export const BAR_DEPTH = 8

/** PIP_BORDER outlines a bar pip drawn flat. */
const PIP_BORDER = '#00000099'

/** NO_WASH is a transparent color. */
const NO_WASH = '#00000000'

/** FRAMES is where the game's ability frame pictures are. */
const FRAMES = 's2r://panorama/images/hud/core/'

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

/** Bar draws the ability display's row for the player on their ability bar. */
export class Bar {
  /** slots keeps the bar's slots between looks. */
  private readonly slots: Kept<BarSlot[]>

  /** now is the clock in seconds; looks are kept for keep seconds. */
  constructor(hud: GuardPanel, now: () => number, keep: number) {
    // The game makes the pips some time after the icons, so a slot without
    // them looks again.
    this.slots = new Kept(
      now,
      keep,
      (slots) =>
        slots.every((slot) => slot.icon.IsValid() && !!slot.pips?.IsValid()),
      () => {
        const rows = barPipRows(hud)
        return barIcons(hud).map((icon) => barSlot(icon, rows))
      },
    )
  }

  /** draw shows the upgrades of each ability of row, and gives back the other slots. */
  draw(row: AbilityRow | undefined): void {
    for (const [index, slot] of this.slots.get().entries()) {
      const ability = row?.abilities?.[index]
      if (ability?.ability) drawBar(slot, ability.upgrades ?? 0)
      else clearBar(slot)
    }
  }

  /** restore gives the bar back to the game, whichever guard drew on it. */
  restore(): void {
    this.slots.forget()
    for (const slot of this.slots.get()) clearBar(slot)
  }
}

/** barSlot finds the parts of the slot of icon, given the bar's rows of pips. */
function barSlot(icon: GuardPanel, rows: readonly GuardPanel[]): BarSlot {
  const pips = pipsOf(icon, rows)
  return {
    icon,
    readOnly: icon.FindChildTraverse('ReadOnlyPipsContainer'),
    pips,
    unlocks: [1, 2, 3]
      .map((tier) => pips?.FindChildTraverse(`AbilityUnlock${tier}`) ?? null)
      .filter((unlock) => unlock !== null),
  }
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

/**
 * drawBar draws upgrades on a bar slot: the frame, ring and cooldown shade
 * of the tier, the read-only pips, and the upgrade pips drawn flat, without
 * the game's cost, flash and train button, which follow its own idea of the
 * upgrades.
 */
function drawBar(
  { icon, readOnly, pips, unlocks }: BarSlot,
  upgrades: number,
): void {
  // Draw the frame of the tier, which an ability with a sub-ability makes
  // room in. Each panel's mark holds what it shows, so only a change, or a
  // panel the game rebuilt, is drawn.
  const tier = tierOf(upgrades)
  const withSub = icon.BHasClass('hasSubAbility')
  if (mark(icon, `${tier}${withSub ? ' sub' : ''}`)) {
    const frame =
      tier >= 2
        ? `ability_frame_passive_${tier}`
        : withSub
          ? 'ability_frame_passive_withsub_0'
          : 'ability_frame_passive_0'
    const background = firstWithClass(icon, 'ability_bg')
    if (background)
      background.style.backgroundImage = `url("${FRAMES}${frame}_psd.vtex")`
    const ring = firstWithClass(icon, 'ability_ring')
    if (ring) ring.style.visibility = tier > 0 ? 'visible' : 'collapse'
    const shade = icon.FindChildTraverse('cooldown_mask')
    if (shade)
      shade.style.opacityMask = `url("${FRAMES}ability_frame_${tier}.vsvg")`
  }
  drawReadOnlyPips(readOnly, upgrades)
  if (!pips) return

  // Show the pips in place of the train button, whatever the game takes.
  if (mark(pips, 'drawn')) {
    for (const id of ['TrainButton', 'LockedMsg']) {
      const part = pips.FindChildTraverse(id)
      if (part) part.style.visibility = 'collapse'
    }
    const row = pips.FindChildTraverse('AbilityUpgradePips')
    if (row) {
      row.style.visibility = 'visible'
      row.style.opacity = '1'
    }
  }

  // Draw each upgrade's pip flat, lit once bought.
  unlocks.forEach((unlock, index) => {
    if (mark(unlock, String(upgrades)))
      drawUnlock(unlock, bought(upgrades, index + 1))
  })
}

/**
 * drawUnlock draws one upgrade of the bar's pips: its pip flat in the
 * read-only pips' colors, without the game's wash, flash and cost.
 */
function drawUnlock(unlock: GuardPanel, on: boolean): void {
  // Clear the game's wash and flash.
  unlock.style.backgroundColor = NO_WASH
  unlock.style.opacity = '1'
  const flash = firstWithClass(unlock, 'upgradeReadyFlash')
  if (flash) flash.style.opacity = '0'

  // Draw the pip as a flat bar.
  const pip = firstWithClass(unlock, 'abilityLevelPip')
  if (pip) {
    pip.style.backgroundImage = 'none'
    pip.style.washColor = NO_WASH
    pip.style.opacity = '1'
    pip.style.width = '18px'
    pip.style.height = '6px'
    pip.style.borderRadius = '2px'
    pip.style.border = `1px solid ${PIP_BORDER}`
    pip.style.backgroundColor = on ? PIP_ON : PIP_OFF
  }

  // Hide the cost.
  const cost = firstWithClass(unlock, 'abilityUpgradeCostLabel')
  if (cost) cost.style.visibility = 'collapse'
}

/** PIP_STYLES are the styles drawBar sets on a bar pip. */
const PIP_STYLES = [
  'backgroundImage',
  'washColor',
  'opacity',
  'width',
  'height',
  'borderRadius',
  'border',
  'backgroundColor',
]

/** clearBar gives a bar slot back to the game: every style drawBar marked goes. */
function clearBar({ icon, readOnly, pips, unlocks }: BarSlot): void {
  // Clear the frame, ring and shade, and the read-only pips.
  if (unmark(icon)) {
    const background = firstWithClass(icon, 'ability_bg')
    if (background) background.style.backgroundImage = null
    const ring = firstWithClass(icon, 'ability_ring')
    if (ring) clearVisibility(ring)
    const shade = icon.FindChildTraverse('cooldown_mask')
    if (shade) shade.style.opacityMask = null
  }
  clearReadOnlyPips(readOnly)
  if (!pips) return

  // Clear the pips' row, then each upgrade's pip.
  if (unmark(pips)) {
    for (const id of ['TrainButton', 'LockedMsg']) {
      const part = pips.FindChildTraverse(id)
      if (part) clearVisibility(part)
    }
    const row = pips.FindChildTraverse('AbilityUpgradePips')
    if (row) {
      clearVisibility(row)
      row.style.opacity = null
    }
  }
  for (const unlock of unlocks) {
    if (!unmark(unlock)) continue
    unlock.style.backgroundColor = null
    unlock.style.opacity = null
    const flash = firstWithClass(unlock, 'upgradeReadyFlash')
    if (flash) flash.style.opacity = null
    const pip = firstWithClass(unlock, 'abilityLevelPip')
    if (pip) for (const name of PIP_STYLES) pip.style[name] = null
    const cost = firstWithClass(unlock, 'abilityUpgradeCostLabel')
    if (cost) clearVisibility(cost)
  }
}
