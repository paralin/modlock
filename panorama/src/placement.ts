// A mod whose root follows placement hears where the player's screen puts its
// interface: the screen's size, the HUD's frame, and the bounds of each node
// it measures, so a world preview or an overlay lines up with them at any
// aspect ratio. Panorama says nothing as it lays a panel out, so
// PlacementFollow reads the layout after each draw and four times a second,
// and reports only what changed. The host keeps the boxes reported before.

import { Agenda, type Schedule } from './agenda.js'
import { maxPlacementLine, writePlacement } from './gen/reports.js'
import { type Box, layoutSize, type Panel } from './panel.js'

/** placementTick is how often, in seconds, a follower reads the layout again. */
export const placementTick = 0.25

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
 * measurePlacement reads where screen laid out hud and each named panel, in
 * layout units from the screen's top left. It returns null until the game has
 * laid out the screen and the HUD, and skips a panel that has no place yet. Of
 * two panels with one name, the first counts.
 */
export function measurePlacement(
  screen: Panel,
  hud: Panel,
  panels: readonly [string, Panel][],
): Measured | null {
  // Window pixels become layout units by the screen's own scale.
  const [width, height] = layoutSize(screen)
  const origin = screen.GetPositionWithinWindow?.()
  if (!(width > 0 && height > 0) || !origin) return null
  const scaleX = screen.actualuiscale_x || 1
  const scaleY = screen.actualuiscale_y || 1
  const boxOf = (panel: Panel): Box | null => {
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

  // Read the frame, then each name's first panel.
  const frame = boxOf(hud)
  if (!frame || !(frame[2] > 0)) return null
  const boxes = new Map<string, Box>()
  for (const [name, panel] of panels) {
    const box = boxes.has(name) ? null : boxOf(panel)
    if (box) boxes.set(name, box)
  }
  return {
    screen: [Math.round(width), Math.round(height)],
    hud: frame,
    boxes,
  }
}

/**
 * placementCommands are the console commands that report a change of
 * placement to mod. Boxes that do not fit one line go in the next, and each
 * line carries the screen and the HUD.
 */
export function placementCommands(
  mod: string,
  { screen, hud }: Measured,
  changed: Iterable<[string, Box]>,
): string[] {
  // Start another line where the next box would not fit.
  const line = (boxes: readonly [string, Box][]) =>
    writePlacement(mod, screen, hud, boxes)
  if (!line([])) return []
  const lines: string[] = []
  let boxes: [string, Box][] = []
  for (const each of changed) {
    const longer = [...boxes, each]
    const full = boxes.length !== 0 && line(longer).length > maxPlacementLine
    if (full) lines.push(line(boxes))
    boxes = full ? [each] : longer
  }
  return [...lines, line(boxes)]
}

/** Send runs one console command. */
export type Send = (line: string) => void

/** Sent is what a following mod last heard, and the tree it heard it for. */
interface Sent {
  readonly generation: bigint
  readonly measured: Measured
}

/**
 * PlacementFollow reports each following mod's placement: all of it when the
 * mod starts to follow, then each change.
 */
export class PlacementFollow {
  /** mods holds the generation of each mod whose root follows placement. */
  private mods: ReadonlyMap<string, bigint> = new Map()
  private readonly sent = new Map<string, Sent>()
  private readonly agenda: Agenda

  constructor(
    private readonly measure: () => ReadonlyMap<string, Measured>,
    private readonly send: Send,
    schedule: Schedule,
  ) {
    this.agenda = new Agenda(schedule)
  }

  /**
   * follow sets the mods whose roots follow placement, each with its tree's
   * generation, as a draw finishes, and reads the placement now; an empty
   * map stops the reading.
   */
  follow(mods: ReadonlyMap<string, bigint>): void {
    this.mods = mods
    if (!this.report()) return
    this.agenda.repeat('placement', placementTick, () => this.report())
  }

  /** report sends what changed, and reports whether any mod still follows. */
  private report(): boolean {
    // A mod that stopped following, or cleared its tree, which the host
    // forgets with it, hears all of it again.
    for (const [mod, { generation }] of this.sent) {
      if (this.mods.get(mod) !== generation) this.sent.delete(mod)
    }
    if (this.mods.size === 0) return false

    // Send each mod the boxes that changed, or the screen and HUD alone.
    for (const [mod, measured] of this.measure()) {
      const generation = this.mods.get(mod)
      if (generation === undefined) continue
      const before = this.sent.get(mod)?.measured
      const changed = [...measured.boxes].filter(
        ([name, box]) => !same(before?.boxes.get(name), box),
      )
      const still =
        same(before?.screen, measured.screen) && same(before?.hud, measured.hud)
      if (still && changed.length === 0) continue
      for (const line of placementCommands(mod, measured, changed)) {
        this.send(line)
      }
      this.sent.set(mod, { generation, measured })
    }
    return true
  }
}

/** same reports whether two boxes or sizes hold the same numbers. */
function same(a: readonly number[] | undefined, b: readonly number[]): boolean {
  return a?.length === b.length && a.every((value, at) => value === b[at])
}
