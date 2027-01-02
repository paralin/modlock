// Custom item presentation: swaps a base item's icon, name and description in
// the HUD inventory slots, active item bar, Tab scoreboard and item tooltip.
// Every write is a marked sibling panel or style so a restore returns the
// stock item UI cleanly.

import type { ItemOverride } from '../../../src/wasm/ui/ui.pb.js'
import { firstWithClass, type GuardPanel, inOrder, top } from './panel.js'
import { mark, unmark } from './pips.js'
import type { DisplayHost } from './tab.js'
import { clearVisibility } from './visibility.js'

/** ITEM_IMAGE_ID names the replacement icon in an item or active slot. */
export const ITEM_IMAGE_ID = 'ModlockItemImage'

/** ITEM_NAME_ID names the replacement label in an active item slot. */
export const ITEM_NAME_ID = 'ModlockItemName'

/** TOOLTIP_IMAGE_ID, TOOLTIP_NAME_ID and TOOLTIP_DESC_ID name tooltip overlays. */
export const TOOLTIP_IMAGE_ID = 'ModlockTooltipImage'
export const TOOLTIP_NAME_ID = 'ModlockTooltipName'
export const TOOLTIP_DESC_ID = 'ModlockTooltipDesc'

/** SCAN_DEPTH bounds how deep under containers item icons and tooltips sit. */
const SCAN_DEPTH = 10

/** ResolvedItem pairs an ItemOverride with its localized base item name. */
interface ResolvedItem {
  readonly override: ItemOverride
  readonly baseName: string
  readonly cssClass: string
}

/** ItemHud applies ItemOverride entries to HUD item slots and tooltips. */
export class ItemHud {
  constructor(
    private readonly hud: GuardPanel,
    private readonly host: DisplayHost,
  ) {}

  /**
   * draw applies overrides across inventory slots, active item slots, Tab
   * scoreboard items and the live item tooltip.
   */
  draw(overrides: readonly ItemOverride[]): void {
    // Restore stock items when no overrides are active.
    if (overrides.length === 0) {
      this.restore()
      return
    }

    // Resolve localized base names once and apply overrides across all surfaces.
    const resolved = overrides.map((override) => ({
      override,
      baseName: this.localizeBase(override.item ?? ''),
      cssClass: override.cssClass ?? '',
    }))
    this.drawInventory(resolved)
    this.drawActiveBar(resolved)
    this.drawTooltips(resolved)
  }

  /** restore removes every item overlay and returns stock icons and tooltips. */
  restore(): void {
    for (const icon of this.modIcons()) restoreModIcon(icon)
    for (const slot of this.activeSlots()) restoreActiveSlot(slot)
    for (const tip of this.tooltips()) restoreTooltip(tip)
  }

  /** drawInventory dresses matching CitadelModIcon panels in HUD and Tab. */
  private drawInventory(items: readonly ResolvedItem[]): void {
    for (const icon of this.modIcons()) {
      const matched = matchModIcon(icon, items, (panel, name) =>
        this.variable(panel, name),
      )
      if (matched && matched.override.image) {
        this.dressModIcon(icon, matched.override.image)
      } else {
        restoreModIcon(icon)
      }
    }
  }

  /** drawActiveBar dresses matching active item slots in #ActiveAbilitiesMenu. */
  private drawActiveBar(items: readonly ResolvedItem[]): void {
    for (const slot of this.activeSlots()) {
      const shownName = this.variable(slot, 'ability_name')
      const matched = items.find(
        (entry) =>
          (entry.baseName !== '' && shownName === entry.baseName) ||
          (entry.cssClass !== '' && slot.BHasClass(entry.cssClass)),
      )
      if (matched && (matched.override.image || matched.override.name)) {
        this.dressActiveSlot(slot, matched.override)
      } else {
        restoreActiveSlot(slot)
      }
    }
  }

  /** drawTooltips dresses live CitadelTooltipModDetails matching an override. */
  private drawTooltips(items: readonly ResolvedItem[]): void {
    for (const tip of this.tooltips()) {
      const shownName = this.variable(tip, 'mod_name')
      const matched = items.find(
        (entry) => entry.baseName !== '' && shownName === entry.baseName,
      )
      if (
        matched &&
        (matched.override.image ||
          matched.override.name ||
          matched.override.description ||
          matched.override.hideTier ||
          matched.override.hidePrice)
      ) {
        this.dressTooltip(tip, matched.override)
      } else {
        restoreTooltip(tip)
      }
    }
  }

  /** dressModIcon replaces a CitadelModIcon's icon with image. */
  private dressModIcon(icon: GuardPanel, image: string): void {
    // Hide the stock icon panels when the override image changes.
    if (!mark(icon, image)) return
    const bg = icon.FindChildTraverse('mod_icon_background') ?? icon
    const ownImage = icon.FindChildTraverse('ModIconImage')
    const ownPanel = icon.FindChildTraverse('mod_icon')
    if (ownImage) ownImage.style.opacity = '0'
    if (ownPanel) ownPanel.style.opacity = '0'

    // Mount or update our replacement image over the slot background.
    let custom = bg.FindChild(ITEM_IMAGE_ID)
    if (!custom) {
      custom = this.host.create('Image', bg, ITEM_IMAGE_ID, {
        scaling: 'stretch-to-fit-preserve-aspect',
      })
      custom.hittest = false
      custom.style.width = '100%'
      custom.style.height = '100%'
      custom.style.ignoreParentFlow = 'true'
    }
    custom.SetImage(image)
  }

  /** dressActiveSlot replaces an active item slot's icon and name label. */
  private dressActiveSlot(slot: GuardPanel, override: ItemOverride): void {
    // Skip work when this active slot already displays the requested override.
    const image = override.image ?? ''
    const name = override.name ?? ''
    if (!mark(slot, `${image}|${name}`)) return

    // Replace the icon inside the active slot when image is set.
    const ownImage = slot.FindChildTraverse('ability_image')
    const existingImg = slot.FindChildTraverse(ITEM_IMAGE_ID)
    if (image !== '' && ownImage) {
      const parent = ownImage.GetParent()
      if (parent) {
        const custom =
          existingImg ??
          this.host.create('Image', parent, ITEM_IMAGE_ID, {
            class: 'ability_image',
            scaling: 'stretch-to-fit-preserve-aspect',
          })
        custom.hittest = false
        custom.style.width = '100%'
        custom.style.height = '100%'
        custom.style.ignoreParentFlow = 'true'
        custom.SetImage(image)
        ownImage.style.opacity = '0'
      }
    } else {
      if (existingImg) existingImg.DeleteAsync(0)
      if (ownImage) ownImage.style.opacity = null
    }

    // Replace the active slot's name label when name is set.
    const ownName = firstWithClass(slot, 'ability_name')
    const existingName = slot.FindChildTraverse(ITEM_NAME_ID)
    if (name !== '' && ownName) {
      const parent = ownName.GetParent()
      if (parent) {
        const custom =
          existingName ??
          this.host.create('Label', parent, ITEM_NAME_ID, {
            class: 'ability_name',
          })
        custom.hittest = false
        custom.text = name
        ownName.style.visibility = 'collapse'
      }
    } else {
      if (existingName) existingName.DeleteAsync(0)
      if (ownName) clearVisibility(ownName)
    }
  }

  /** dressTooltip swaps icon, name and description in CitadelTooltipModDetails. */
  private dressTooltip(tip: GuardPanel, override: ItemOverride): void {
    // Skip work when this tooltip already displays the requested override.
    const image = override.image ?? ''
    const name = override.name ?? ''
    const desc = override.description ?? ''
    const hideTier = Boolean(override.hideTier)
    const hidePrice = Boolean(override.hidePrice)
    if (
      !mark(
        tip,
        `${image}|${name}|${desc}|${hideTier ? 1 : 0}|${hidePrice ? 1 : 0}`,
      )
    ) {
      return
    }

    // Replace the tooltip's header icon.
    const modImage = tip.FindChildTraverse('ModImage')
    const existingImg = tip.FindChildTraverse(TOOLTIP_IMAGE_ID)
    if (image !== '' && modImage) {
      const parent = modImage.GetParent()
      if (parent) {
        const custom =
          existingImg ??
          this.host.create('Image', parent, TOOLTIP_IMAGE_ID, {
            class: 'mod_icon',
            scaling: 'stretch-to-fit-preserve-aspect',
          })
        custom.hittest = false
        custom.style.width = '100%'
        custom.style.height = '100%'
        custom.style.ignoreParentFlow = 'true'
        custom.SetImage(image)
        modImage.style.opacity = '0'
      }
    } else {
      if (existingImg) existingImg.DeleteAsync(0)
      if (modImage) modImage.style.opacity = null
    }

    // Replace the tooltip's title label.
    const modName = tip.FindChildTraverse('ModName')
    const existingName = tip.FindChildTraverse(TOOLTIP_NAME_ID)
    if (name !== '' && modName) {
      const parent = modName.GetParent()
      if (parent) {
        const custom =
          existingName ??
          this.host.create('Label', parent, TOOLTIP_NAME_ID, {
            class: 'ModName',
          })
        custom.hittest = false
        custom.text = name
        if (parent.MoveChildAfter) parent.MoveChildAfter(custom, modName)
        modName.style.visibility = 'collapse'
      }
    } else {
      if (existingName) existingName.DeleteAsync(0)
      if (modName) clearVisibility(modName)
    }

    // Replace the tooltip's description section when description is set.
    const sections = tip.FindChildTraverse('SectionsContainer')
    const existingDesc = tip.FindChildTraverse(TOOLTIP_DESC_ID)
    if (desc !== '' && sections) {
      const parent = sections.GetParent()
      if (parent) {
        const custom =
          existingDesc ??
          this.host.create('Label', parent, TOOLTIP_DESC_ID, {
            class: 'ModInfoLabel',
          })
        custom.hittest = false
        custom.text = desc
        custom.style.padding = '12px'
        custom.style.color = '#f3f0e7'
        if (parent.MoveChildAfter) parent.MoveChildAfter(custom, sections)
        sections.style.visibility = 'collapse'
      }
    } else {
      if (existingDesc) existingDesc.DeleteAsync(0)
      if (sections) clearVisibility(sections)
    }

    // Hide or restore the base item's tier indicators and soul price.
    toggleTooltipTier(tip, hideTier)
    toggleTooltipPrice(tip, hidePrice)
  }

  /** modIcons returns HUD inventory and Tab scoreboard CitadelModIcon panels. */
  private modIcons(): GuardPanel[] {
    const roots = [
      this.hud
        .FindChildTraverse('StatsAndModsContainer')
        ?.FindChildTraverse('ModsContainer'),
      this.hud.FindChildTraverse('TopBar'),
    ].filter((panel): panel is GuardPanel => panel != null)
    return roots.flatMap((root) =>
      inOrder(
        root,
        SCAN_DEPTH,
        (panel) => panel.paneltype === 'CitadelModIcon',
      ),
    )
  }

  /** activeSlots returns the active item slots under #ActiveAbilitiesMenu. */
  private activeSlots(): GuardPanel[] {
    const menu = this.hud.FindChildTraverse('ActiveAbilitiesMenu')
    if (!menu) return []
    return inOrder(
      menu,
      SCAN_DEPTH,
      (panel) =>
        panel.paneltype === 'DraggableAbilityIcon' ||
        /^slot_item_\d+$/.test(panel.id),
    )
  }

  /** tooltips returns live CitadelTooltipModDetails panels in TooltipManager. */
  private tooltips(): GuardPanel[] {
    const manager =
      top(this.hud).FindChildTraverse('TooltipManager') ??
      this.hud.FindChild('TooltipManager')
    if (!manager) return []
    return inOrder(
      manager,
      SCAN_DEPTH,
      (panel) => panel.paneltype === 'CitadelTooltipModDetails',
    )
  }

  /** localizeBase resolves #<item> against the HUD, returning '' when unknown. */
  private localizeBase(item: string): string {
    if (item === '') return ''
    const token = `#${item}`
    const value = this.host.localize(token, this.hud)
    return value === token ? '' : value
  }

  /** variable reads a dialog variable of panel, or '' when unset. */
  private variable(panel: GuardPanel, name: string): string {
    const value = this.host.localize(`{s:${name}}`, panel)
    return value.includes('{s:') ? '' : value
  }
}

/** matchModIcon returns the first item override matching a CitadelModIcon. */
function matchModIcon(
  icon: GuardPanel,
  items: readonly ResolvedItem[],
  variable: (panel: GuardPanel, name: string) => string,
): ResolvedItem | undefined {
  const attr = icon.GetAttributeString('ability_id', '')
  const shownName = variable(icon, 'mod_name')
  return items.find(
    (entry) =>
      (entry.cssClass !== '' && icon.BHasClass(entry.cssClass)) ||
      (attr !== '' && attr === entry.override.item) ||
      (entry.baseName !== '' && shownName === entry.baseName),
  )
}

/** restoreModIcon removes custom icon overlays on a CitadelModIcon. */
function restoreModIcon(icon: GuardPanel): void {
  // Remove the replacement image and reveal the stock icon panels.
  if (!unmark(icon)) return
  const custom = icon.FindChildTraverse(ITEM_IMAGE_ID)
  if (custom) custom.DeleteAsync(0)
  const ownImage = icon.FindChildTraverse('ModIconImage')
  const ownPanel = icon.FindChildTraverse('mod_icon')
  if (ownImage) ownImage.style.opacity = null
  if (ownPanel) ownPanel.style.opacity = null
}

/** restoreActiveSlot restores an active item slot's stock icon and name. */
function restoreActiveSlot(slot: GuardPanel): void {
  // Delete our replacement icon and name panels.
  if (!unmark(slot)) return
  const customImg = slot.FindChildTraverse(ITEM_IMAGE_ID)
  if (customImg) customImg.DeleteAsync(0)
  const customName = slot.FindChildTraverse(ITEM_NAME_ID)
  if (customName) customName.DeleteAsync(0)

  // Restore opacity and visibility on the stock slot children.
  const ownImage = slot.FindChildTraverse('ability_image')
  if (ownImage) ownImage.style.opacity = null
  const ownName = firstWithClass(slot, 'ability_name')
  if (ownName) clearVisibility(ownName)
}

/** restoreTooltip restores a CitadelTooltipModDetails to stock content. */
function restoreTooltip(tip: GuardPanel): void {
  // Delete our replacement icon, title and description panels.
  if (!unmark(tip)) return
  for (const id of [TOOLTIP_IMAGE_ID, TOOLTIP_NAME_ID, TOOLTIP_DESC_ID]) {
    const custom = tip.FindChildTraverse(id)
    if (custom) custom.DeleteAsync(0)
  }

  // Restore the stock tooltip's icon, title, sections, tier and price.
  const modImage = tip.FindChildTraverse('ModImage')
  if (modImage) modImage.style.opacity = null
  const modName = tip.FindChildTraverse('ModName')
  if (modName) clearVisibility(modName)
  const sections = tip.FindChildTraverse('SectionsContainer')
  if (sections) clearVisibility(sections)
  toggleTooltipTier(tip, false)
  toggleTooltipPrice(tip, false)
}

/** toggleTooltipTier collapses or restores tier indicators on a mod tooltip. */
function toggleTooltipTier(tip: GuardPanel, hide: boolean): void {
  for (const id of [
    'TierContainer',
    'TierBonusContainer',
    'Xmas2026BrokerIcon',
  ]) {
    const panel = tip.FindChildTraverse(id)
    if (!panel) continue
    if (hide) panel.style.visibility = 'collapse'
    else clearVisibility(panel)
  }
  const brokerTier = firstWithClass(tip, 'ModBrokerTierLabel')
  if (brokerTier) {
    if (hide) brokerTier.style.visibility = 'collapse'
    else clearVisibility(brokerTier)
  }
}

/** toggleTooltipPrice collapses or restores the soul cost on a mod tooltip. */
function toggleTooltipPrice(tip: GuardPanel, hide: boolean): void {
  const cost = firstWithClass(tip, 'ModCostContainer')
  if (!cost) return
  if (hide) cost.style.visibility = 'collapse'
  else clearVisibility(cost)
}
