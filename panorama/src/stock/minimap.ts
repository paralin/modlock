// Custom markers on the game's minimap: each marker sits under #hud_minimap at
// its projected world coordinates so it pans, zooms and flips with the map.
// Every panel carries a mark attribute so a restore or a reloaded guard removes
// all markers cleanly.

import type {
  MinimapBounds,
  MinimapMarker,
} from '../../../src/wasm/ui/ui.pb.js'
import { children, type GuardPanel, rgbaColor } from './panel.js'
import { DRAWN_MARK } from './pips.js'
import type { DisplayHost } from './tab.js'

/** MINIMAP_MARKER_MARK names the attribute storing a custom marker's id. */
export const MINIMAP_MARKER_MARK = 'modlock_minimap_marker'

/** MARKER_IMAGE_ID names the image child inside a marker panel. */
const MARKER_IMAGE_ID = 'ModlockMarkerImage'

/** DEFAULT_BOUNDS matches Deadlock's standard map citadel_minimap_boundary. */
const DEFAULT_BOUNDS = {
  minX: -10752,
  minY: -10752,
  maxX: 10752,
  maxY: 10752,
}

/** DEFAULT_MARKER_SIZE is the marker diameter in layout pixels when unset. */
const DEFAULT_MARKER_SIZE = 24

/** DEFAULT_MARKER_Z places custom markers above stock players and objectives. */
const DEFAULT_MARKER_Z = 25

/** MinimapHud reconciles custom markers inside #hud_minimap. */
export class MinimapHud {
  constructor(
    private readonly hud: GuardPanel,
    private readonly host: DisplayHost,
  ) {}

  /**
   * draw places or updates each marker in markers inside #hud_minimap and
   * deletes markers no longer present.
   */
  draw(markers: readonly MinimapMarker[], bounds?: MinimapBounds): void {
    // Locate the minimap panel; skip until the game builds it.
    const minimap = this.findMinimap()
    if (!minimap) return

    // Index existing custom markers by their id so updates happen in place.
    const existing = new Map<string, GuardPanel>()
    for (const child of children(minimap)) {
      const id = child.GetAttributeString(MINIMAP_MARKER_MARK, '')
      if (id !== '') existing.set(id, child)
    }

    // Resolve the projection bounds and map flip state once per pass.
    const box = resolveBounds(bounds)
    const inverted = minimap.BHasClass('invert_map')
    const kept = new Set<string>()

    // Create or update each desired marker in place.
    for (const marker of markers) {
      const id = marker.id ?? ''
      if (id === '') continue
      kept.add(id)
      let panel = existing.get(id)
      if (!panel) {
        panel = this.host.create('Panel', minimap, '', {})
        panel.hittest = false
        panel.SetAttributeString(MINIMAP_MARKER_MARK, id)
        existing.set(id, panel)
      }
      this.paint(panel, marker, box, inverted)
    }

    // Delete markers removed since the last draw.
    for (const [id, panel] of existing) {
      if (!kept.has(id)) panel.DeleteAsync(0)
    }
  }

  /** restore removes every custom marker from #hud_minimap, any guard's included. */
  restore(): void {
    const minimap = this.findMinimap()
    if (!minimap) return
    for (const child of children(minimap)) {
      if (child.GetAttributeString(MINIMAP_MARKER_MARK, '') !== '') {
        child.DeleteAsync(0)
      }
    }
  }

  /** findMinimap finds the game's HudMinimap panel under the HUD. */
  private findMinimap(): GuardPanel | null {
    return (
      this.hud.FindChildTraverse('hud_minimap') ??
      this.hud.FindChildTraverse('minimap_persp')
    )
  }

  /** paint updates one marker panel when its projected state changed. */
  private paint(
    panel: GuardPanel,
    marker: MinimapMarker,
    box: typeof DEFAULT_BOUNDS,
    inverted: boolean,
  ): void {
    // Project world coordinates to normalized minimap fractions.
    const u = clamp((finite(marker.x) - box.minX) / (box.maxX - box.minX), 0, 1)
    const v = clamp(
      1 - (finite(marker.y) - box.minY) / (box.maxY - box.minY),
      0,
      1,
    )
    const size = clamp(marker.size || DEFAULT_MARKER_SIZE, 4, 128)
    const zIndex = marker.zIndex || DEFAULT_MARKER_Z
    const image = marker.image ?? ''
    const rgba = marker.color ? rgbaColor(marker.color) : ''

    // Skip panel writes when nothing visible changed.
    const state = `${u.toFixed(4)} ${v.toFixed(4)} ${size} ${zIndex} ${inverted ? 1 : 0} ${image} ${rgba}`
    if (panel.GetAttributeString(DRAWN_MARK, '') === state) return
    panel.SetAttributeString(DRAWN_MARK, state)

    // Position the marker centered on its normalized coordinates.
    panel.style.x = `${(u * 100).toFixed(3)}%`
    panel.style.y = `${(v * 100).toFixed(3)}%`
    panel.style.width = `${size}px`
    panel.style.height = `${size}px`
    panel.style.marginLeft = `${(-size / 2).toFixed(1)}px`
    panel.style.marginTop = `${(-size / 2).toFixed(1)}px`
    panel.style.zIndex = String(zIndex)
    panel.style.transform = inverted ? 'scaleX(-1) scaleY(-1)' : null

    // Render either the named icon or a solid colored dot.
    const icon = panel.FindChild(MARKER_IMAGE_ID)
    if (image !== '') {
      panel.style.backgroundColor = null
      panel.style.borderRadius = null
      const img =
        icon ??
        this.host.create('Image', panel, MARKER_IMAGE_ID, {
          scaling: 'stretch-to-fit-preserve-aspect',
        })
      img.hittest = false
      img.visible = true
      img.style.width = '100%'
      img.style.height = '100%'
      img.SetImage(image)
      img.style.washColor = rgba || null
      return
    }

    // Fall back to a circular dot when no icon is supplied.
    if (icon) icon.DeleteAsync(0)
    panel.style.backgroundColor = rgba || 'rgba(255, 255, 255, 1.000)'
    panel.style.borderRadius = '50%'
  }
}

/** resolveBounds returns bounds when finite and non-empty, else DEFAULT_BOUNDS. */
function resolveBounds(bounds?: MinimapBounds): typeof DEFAULT_BOUNDS {
  if (
    bounds &&
    Number.isFinite(bounds.minX) &&
    Number.isFinite(bounds.minY) &&
    Number.isFinite(bounds.maxX) &&
    Number.isFinite(bounds.maxY) &&
    (bounds.maxX ?? 0) > (bounds.minX ?? 0) &&
    (bounds.maxY ?? 0) > (bounds.minY ?? 0)
  ) {
    return {
      minX: bounds.minX!,
      minY: bounds.minY!,
      maxX: bounds.maxX!,
      maxY: bounds.maxY!,
    }
  }
  return DEFAULT_BOUNDS
}

/** finite returns value when finite, or zero otherwise. */
function finite(value: number | undefined): number {
  return value !== undefined && Number.isFinite(value) ? value : 0
}

/** clamp bounds value between low and high. */
function clamp(value: number, low: number, high: number): number {
  return Math.min(high, Math.max(low, value))
}
