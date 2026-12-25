// An ability's upgrades as the display draws them: a mark on each panel it
// styles, and the read-only pips under an icon.

import type { GuardPanel } from './panel.js'

/**
 * DRAWN_MARK names the attribute on each game panel the display styled,
 * holding what it drew, so it writes again only on a change and a restore
 * finds it.
 */
export const DRAWN_MARK = 'modlock_drawn'

/** TIERS is the number of upgrades an ability takes after its unlock. */
const TIERS = 3

/**
 * PIP_ON and PIP_OFF are the game's read-only pip colors: its deadlockGreen
 * once bought, else black.
 */
export const PIP_ON = '#69e799'
export const PIP_OFF = 'black'

/**
 * drawReadOnlyPips colors an icon's read-only pips by upgrades; Pip1 is the
 * first upgrade.
 */
export function drawReadOnlyPips(
  box: GuardPanel | null,
  upgrades: number,
): void {
  if (!box || !mark(box, String(upgrades))) return
  for (let tier = 1; tier <= TIERS; tier++) {
    const pip = box.FindChildTraverse(`Pip${tier}`)
    if (pip)
      pip.style.backgroundColor = bought(upgrades, tier) ? PIP_ON : PIP_OFF
  }
}

/** clearReadOnlyPips gives an icon's read-only pips back to the game. */
export function clearReadOnlyPips(box: GuardPanel | null): void {
  if (!box || !unmark(box)) return
  for (let tier = 1; tier <= TIERS; tier++) {
    const pip = box.FindChildTraverse(`Pip${tier}`)
    if (pip) pip.style.backgroundColor = null
  }
}

/** mark records value as drawn on panel, reporting whether it changed. */
export function mark(panel: GuardPanel, value: string): boolean {
  if (panel.GetAttributeString(DRAWN_MARK, '') === value) return false
  panel.SetAttributeString(DRAWN_MARK, value)
  return true
}

/** unmark drops panel's drawn mark, reporting whether it had one. */
export function unmark(panel: GuardPanel): boolean {
  if (panel.GetAttributeString(DRAWN_MARK, '') === '') return false
  panel.SetAttributeString(DRAWN_MARK, '')
  return true
}

/** bought reports whether upgrades holds tier. */
export function bought(upgrades: number, tier: number): boolean {
  return (upgrades & (1 << tier)) !== 0
}

/** tierOf counts the upgrades bought after the unlock. */
export function tierOf(upgrades: number): number {
  let tier = 0
  for (let n = 1; n <= TIERS; n++) if (bought(upgrades, n)) tier++
  return tier
}
