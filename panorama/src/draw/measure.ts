// Where the screen lays out what the drawing made, in layout units, the units
// a mod's styles use.

import type { Drawn } from './drawn.js'
import type { Panel, Panorama } from './panel.js'

/** Box is a panel's bounds in layout units: x, y, width and height. */
export type Box = readonly [number, number, number, number]

/**
 * Measured is where the screen lays out one mod's interface: the screen's
 * size, the HUD's frame, and the bounds of each node the tree measures.
 */
export interface Measured {
  readonly screen: readonly [number, number]
  readonly hud: Box
  readonly boxes: ReadonlyMap<string, Box>
}

/**
 * layoutSize returns panel's laid-out width and height in layout units, the
 * units a mod's styles use: window pixels over the panel's UI scale.
 */
export function layoutSize(panel: Panel): [number, number] {
  return [
    (panel.actuallayoutwidth ?? 0) / (panel.actualuiscale_x || 1),
    (panel.actuallayoutheight ?? 0) / (panel.actualuiscale_y || 1),
  ]
}

/**
 * measureRoots reads where screen laid out each mod in roots, given as its
 * drawn nodes, in layout units from the screen's top left. frame returns the
 * HUD's frame, asked for only once there is something to measure. Nothing is
 * read until the game has laid out the screen and the frame, and a measured
 * node is skipped until its panel is laid out; of two nodes with one name, the
 * first drawn counts.
 */
export function measureRoots(
  screen: Panel,
  frame: () => Panel,
  roots: ReadonlyMap<string, Iterable<Drawn>>,
): Map<string, Measured> {
  // Nothing to read before the game sized the screen.
  const measured = new Map<string, Measured>()
  const [width, height] = layoutSize(screen)
  const origin = screen.GetPositionWithinWindow?.()
  if (!(width > 0 && height > 0) || !origin) return measured

  // Window pixels become layout units by the screen's own scale.
  const scaleX = screen.actualuiscale_x || 1
  const scaleY = screen.actualuiscale_y || 1
  const box = (panel: Panel): Box | null => {
    const at = panel.IsValid() ? panel.GetPositionWithinWindow?.() : null
    if (!at) return null
    const [w, h] = layoutSize(panel)
    return [
      Math.round((at.x - origin.x) / scaleX),
      Math.round((at.y - origin.y) / scaleY),
      Math.round(w),
      Math.round(h),
    ]
  }

  // Read the frame once the game has laid it out, then each mod's nodes.
  if (roots.size === 0) return measured
  const hud = box(frame())
  if (!hud || !(hud[2] > 0)) return measured
  for (const [mod, nodes] of roots) {
    const boxes = new Map<string, Box>()
    for (const each of nodes) {
      if (!each.measure || boxes.has(each.measure)) continue
      const at = box(each.panel)
      if (at) boxes.set(each.measure, at)
    }
    measured.set(mod, {
      screen: [Math.round(width), Math.round(height)],
      hud,
      boxes,
    })
  }
  return measured
}

/**
 * hudFrameClass is the game's class for a panel that fills the box its HUD
 * lays out in: the screen, or its middle 1920 layout units when the player
 * keeps a wide screen's HUD there. The game's HUD sheet sizes it, so the
 * frame follows the player's setting as it changes.
 */
const hudFrameClass = 'clamp_width'

/** HudFrame keeps the panel that fills the HUD's frame, once a mod asks for it. */
export class HudFrame {
  private frame: Panel | null = null

  constructor(
    private readonly panorama: Panorama,
    private readonly parent: Panel,
  ) {}

  /**
   * panel returns the frame, making it the first time, and again once the game
   * deleted it with the HUD: a pass-through panel with the game's own class
   * for it.
   */
  panel(): Panel {
    // Reuse the frame while the game holds it.
    if (this.frame?.IsValid()) return this.frame
    const frame = this.panorama.CreatePanel('Panel', this.parent, 'ModlockHud')
    this.frame = frame

    // It passes clicks through and fills the screen, until the game's clamp
    // narrows it to the middle 16:9.
    frame.hittest = false
    frame.AddClass(hudFrameClass)
    frame.style.width = '100%'
    frame.style.height = '100%'
    frame.style.horizontalAlign = 'center'
    return frame
  }
}
