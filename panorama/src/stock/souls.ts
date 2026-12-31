// Unsecured-souls readout override under the player's souls counter
// (#gold_and_ap_container -> .hudDeathGoldContainer). While set, it hides the
// stock label so C++'s dialog variable cannot flicker over it and shows a
// marked sibling label with the mod's count. Clearing or leaving restores the
// stock readout cleanly.

import { firstWithClass, type GuardPanel } from './panel.js'
import type { DisplayHost } from './tab.js'
import { clearVisibility } from './visibility.js'

/** SOULS_MARK marks panels whose visibility SoulsHud overrode. */
export const SOULS_MARK = 'modlock_unsecured_souls'

/** SOULS_LABEL_ID names the replacement unsecured-souls label. */
export const SOULS_LABEL_ID = 'ModlockUnsecuredSouls'

/** SoulsHud overrides the unsecured-souls line under the player's souls. */
export class SoulsHud {
  constructor(
    private readonly hud: GuardPanel,
    private readonly host: DisplayHost,
  ) {}

  /**
   * draw displays amount in the game's unsecured-souls line when defined, hides
   * the line when amount is 0, and restores stock behavior when undefined.
   */
  draw(amount: number | undefined): void {
    // When unset, return full control to the game's own stylesheets.
    if (amount === undefined) {
      this.restore()
      return
    }

    // Locate the souls container and its unsecured-souls row.
    const root = this.hud.FindChildTraverse('gold_and_ap_container')
    if (!root) return
    const row = firstWithClass(root, 'hudDeathGoldContainer')
    if (!row) return
    const stockLabel = row.FindChildTraverse('hudDeathGoldLabel')

    // Hide the row when the count is zero or while the shop / infinite-money
    // states collapse it in stock HUD CSS.
    const suppressed =
      root.BHasClass('gShopOpen') || root.BHasClass('infiniteMoney')
    const count = Math.max(0, Math.floor(amount))
    if (count === 0 || suppressed) {
      row.SetAttributeString(SOULS_MARK, '0')
      row.style.visibility = 'collapse'
      const custom = row.FindChild(SOULS_LABEL_ID)
      if (custom) custom.DeleteAsync(0)
      if (stockLabel && stockLabel.GetAttributeString(SOULS_MARK, '') !== '') {
        stockLabel.SetAttributeString(SOULS_MARK, '')
        clearVisibility(stockLabel)
      }
      return
    }

    // Show the row with a sibling label so C++'s dialog variable never fights us.
    row.SetAttributeString(SOULS_MARK, String(count))
    row.style.visibility = 'visible'
    if (stockLabel) {
      stockLabel.SetAttributeString(SOULS_MARK, '1')
      stockLabel.style.visibility = 'collapse'
    }
    let label = row.FindChild(SOULS_LABEL_ID)
    if (!label) {
      label = this.host.create('Label', row, SOULS_LABEL_ID, {
        class: 'death_penalty_gold',
      })
      label.style.marginRight = '3px'
      label.style.visibility = 'visible'
      if (stockLabel && row.MoveChildAfter) {
        row.MoveChildAfter(label, stockLabel)
      }
    }
    const text = String(count)
    if (label.text !== text) label.text = text
  }

  /** restore removes the override label and returns visibility to stock CSS. */
  restore(): void {
    // Locate the unsecured-souls row and delete our replacement label.
    const root = this.hud.FindChildTraverse('gold_and_ap_container')
    if (!root) return
    const row = firstWithClass(root, 'hudDeathGoldContainer')
    if (!row) return
    const custom = row.FindChild(SOULS_LABEL_ID)
    if (custom) custom.DeleteAsync(0)

    // Clear visibility overrides on the stock label and row container.
    const stockLabel = row.FindChildTraverse('hudDeathGoldLabel')
    if (stockLabel && stockLabel.GetAttributeString(SOULS_MARK, '') !== '') {
      stockLabel.SetAttributeString(SOULS_MARK, '')
      clearVisibility(stockLabel)
    }
    if (row.GetAttributeString(SOULS_MARK, '') !== '') {
      row.SetAttributeString(SOULS_MARK, '')
      clearVisibility(row)
    }
  }
}
