// The guard hides a panel by an inline style and marks what the style
// replaced, so any later guard can give the panel back as it was.

import { clearVisibility } from '../visibility.js'
import type { GuardPanel } from './panel.js'

/**
 * HIDDEN_MARK names the attribute on each panel the guard hid. On a panel a
 * named part claims its value is "sheets"; on any other it is the inline
 * visibility the guard's collapse replaced: "none" for no inline value,
 * "visible" or "collapse". An earlier release wrote "shown" or "unseen" over
 * a panel with no inline value. The mark outlives the script, so a guard
 * that starts again gives back what an earlier one hid.
 */
export const HIDDEN_MARK = 'modlock_hidden'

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
 * ../../StockPanel.tla.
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
