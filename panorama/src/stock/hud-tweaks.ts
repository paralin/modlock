// HudTweaks coordinates the stock HUD customizations a screen's roots request:
// custom minimap markers, top-bar 7+ player layout with portraits and badges,
// the unsecured-souls readout, and custom item icon/name/tooltip overrides.
// Every customization lives inside StockGuard's lease and restores cleanly
// when cleared, on disconnect, in the hideout, or on script reload.

import type {
  ItemOverride,
  MinimapBounds,
  MinimapMarker,
  TopBarPlayer,
} from '../../../src/wasm/ui/ui.pb.js'
import { ItemHud } from './items.js'
import { MinimapHud } from './minimap.js'
import type { GuardPanel } from './panel.js'
import { SoulsHud } from './souls.js'
import type { DisplayHost } from './tab.js'
import { TopBarHud } from './top-bar.js'

/** HudTweaksState holds all stock-HUD customizations read from a screen. */
export interface HudTweaksState {
  readonly minimapMarkers: readonly MinimapMarker[]
  readonly minimapBounds?: MinimapBounds
  readonly topBarDisplay: readonly TopBarPlayer[]
  readonly unsecuredSouls?: number
  readonly itemDisplay: readonly ItemOverride[]
}

/** emptyHudTweaks returns a state with no stock-HUD customizations active. */
export function emptyHudTweaks(): HudTweaksState {
  return {
    minimapMarkers: [],
    topBarDisplay: [],
    itemDisplay: [],
  }
}

/** hasHudTweaks reports whether state carries any explicit customization. */
export function hasHudTweaks(state: HudTweaksState): boolean {
  return (
    state.minimapMarkers.length > 0 ||
    state.topBarDisplay.length > 0 ||
    state.unsecuredSouls !== undefined ||
    state.itemDisplay.length > 0
  )
}

/** HudTweaks owns all four stock-HUD customization controllers under one guard. */
export class HudTweaks {
  private state: HudTweaksState = emptyHudTweaks()
  private readonly minimap: MinimapHud
  private readonly topBar: TopBarHud
  private readonly souls: SoulsHud
  private readonly items: ItemHud
  private active = false

  constructor(
    hud: GuardPanel,
    host: DisplayHost,
    now: () => number,
    keep: number,
    private readonly allowed: () => boolean,
  ) {
    // Wire every surface controller and clear any stale marks from prior loads.
    this.minimap = new MinimapHud(hud, host)
    this.topBar = new TopBarHud(hud, host, now, keep)
    this.souls = new SoulsHud(hud, host)
    this.items = new ItemHud(hud, host)
    this.restore()
  }

  /** take stores the customizations requested by the latest screen. */
  take(state: HudTweaksState): void {
    this.state = state
  }

  /**
   * apply reconciles every customization while allowed, or restores all of
   * them otherwise. Reports whether the guard should keep ticking.
   */
  apply(): boolean {
    // Restore everything once the session lease ends or the player leaves.
    if (!this.allowed()) {
      if (this.active) this.restore()
      return false
    }

    // Reconcile each stock-HUD surface in place.
    const {
      minimapMarkers,
      minimapBounds,
      topBarDisplay,
      unsecuredSouls,
      itemDisplay,
    } = this.state
    if (minimapMarkers.length > 0) {
      this.minimap.draw(minimapMarkers, minimapBounds)
    } else if (this.active) {
      this.minimap.restore()
    }
    const topBarActive = this.topBar.draw(topBarDisplay)
    this.souls.draw(unsecuredSouls)
    this.items.draw(itemDisplay)

    // Record whether any customization remains active for tick scheduling.
    this.active = topBarActive || hasHudTweaks(this.state)
    return this.active
  }

  /** restore undoes every customization across the stock HUD. */
  restore(): void {
    // Undo each controller's writes and mark the guard idle.
    this.minimap.restore()
    this.topBar.restore()
    this.souls.restore()
    this.items.restore()
    this.active = false
  }
}
