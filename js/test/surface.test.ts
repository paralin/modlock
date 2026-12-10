import { describe, expect, it } from 'bun:test'
import {
  nearestSurface,
  planeAxes,
  surfaceDistance,
  type Surface,
  SurfaceTracker,
  type SurfaceRay,
} from '../src/surface.js'

const floorRay =
  (maxX = Infinity): SurfaceRay =>
  (from, to) => {
    if (from.z <= 0 || to.z > 0) return undefined
    const t = from.z / (from.z - to.z)
    const x = from.x + (to.x - from.x) * t
    const y = from.y + (to.y - from.y) * t
    if (Math.abs(x) > maxX) return undefined
    return { position: { x, y, z: 0 }, normal: { x: 0, y: 0, z: 1 } }
  }

describe('surface', () => {
  it('builds orthonormal planeAxes for level and vertical planes', () => {
    for (const n of [
      { x: 0, y: 0, z: 1 },
      { x: 1, y: 0, z: 0 },
      { x: 0, y: -1, z: 0 },
    ]) {
      const { u, v } = planeAxes(n)
      expect(Math.abs(Math.hypot(u.x, u.y, u.z) - 1)).toBeLessThanOrEqual(1e-5)
      expect(Math.abs(Math.hypot(v.x, v.y, v.z) - 1)).toBeLessThanOrEqual(1e-5)
      expect(Math.abs(u.x * n.x + u.y * n.y + u.z * n.z)).toBeLessThanOrEqual(
        1e-5,
      )
      expect(Math.abs(v.x * n.x + v.y * n.y + v.z * n.z)).toBeLessThanOrEqual(
        1e-5,
      )
      expect(Math.abs(u.x * v.x + u.y * v.y + u.z * v.z)).toBeLessThanOrEqual(
        1e-5,
      )
    }
  })

  it('measures a bounded floor without crossing its edge and keeps it stable', () => {
    const tracker = new SurfaceTracker({ ray: floorRay(300) })
    const changed = tracker.prepare(
      { x: 0, y: 0, z: 20 },
      { x: 0, y: 0, z: 0 },
      8,
    )
    expect(changed).toBe(true)
    expect(tracker.surfaces.length).toBe(1)
    const rect = tracker.surfaces[0]!
    const edge = rect.centre.x + rect.half[0]
    expect(edge).toBeLessThanOrEqual(301)
    expect(edge).toBeGreaterThan(259)

    const held = tracker.surfaces
    const again = tracker.prepare(
      { x: 50, y: 10, z: 30 },
      { x: 100, y: 0, z: 0 },
      8,
    )
    expect(again).toBe(false)
    expect(tracker.surfaces).toBe(held)
  })

  it('measures two new surfaces in one frame by default', () => {
    const corner: SurfaceRay = (from, to) => {
      let best:
        | {
            t: number
            position: { x: number; y: number; z: number }
            normal: { x: number; y: number; z: number }
          }
        | undefined
      if (from.z > 0 && to.z <= 0) {
        const t = from.z / (from.z - to.z)
        best = {
          t,
          position: {
            x: from.x + (to.x - from.x) * t,
            y: from.y + (to.y - from.y) * t,
            z: 0,
          },
          normal: { x: 0, y: 0, z: 1 },
        }
      }
      if (from.x < 100 && to.x >= 100) {
        const t = (100 - from.x) / (to.x - from.x)
        if (!best || t < best.t) {
          best = {
            t,
            position: {
              x: 100,
              y: from.y + (to.y - from.y) * t,
              z: from.z + (to.z - from.z) * t,
            },
            normal: { x: -1, y: 0, z: 0 },
          }
        }
      }
      return best ? { position: best.position, normal: best.normal } : undefined
    }
    const tracker = new SurfaceTracker({ ray: corner })
    tracker.prepare({ x: 80, y: 0, z: 20 }, { x: 200, y: 0, z: 0 }, 8)
    expect(tracker.surfaces.length).toBe(2)
  })

  it('computes nearestSurface and surfaceDistance', () => {
    const d = nearestSurface({ x: 0, y: 0, z: 25 }, 100, { ray: floorRay() })
    expect(d).toBeDefined()
    expect(Math.abs(d! - 25)).toBeLessThanOrEqual(1e-4)
    const dist = surfaceDistance(
      {
        normal: { x: 0, y: 0, z: 1 },
        distance: 0,
        centre: { x: 0, y: 0, z: 0 },
        half: [100, 100],
      },
      { x: 130, y: 0, z: 40 },
    )
    expect(Math.abs(dist - 50)).toBeLessThanOrEqual(1e-4)
  })
})

type Vec = { x: number; y: number; z: number }
type Axis = 'x' | 'y' | 'z'

/** Panel is a flat solid rectangle across one axis, bounded on the others. */
interface Panel {
  readonly axis: Axis
  readonly at: number
  readonly lo: readonly [number, number]
  readonly hi: readonly [number, number]
}

const others: Record<Axis, readonly [Axis, Axis]> = {
  x: ['y', 'z'],
  y: ['x', 'z'],
  z: ['x', 'y'],
}

/** panelRay traces a scene of panels, solid from both sides. */
const panelRay =
  (panels: readonly Panel[]): SurfaceRay =>
  (from, to) => {
    let best: { t: number; position: Vec; normal: Vec } | undefined
    for (const p of panels) {
      const f = from[p.axis]
      const e = to[p.axis]
      if (f === p.at || (f - p.at) * (e - p.at) > 0) continue
      const t = (p.at - f) / (e - f)
      const position = {
        x: from.x + (to.x - from.x) * t,
        y: from.y + (to.y - from.y) * t,
        z: from.z + (to.z - from.z) * t,
      }
      const [i, j] = others[p.axis]
      if (position[i] < p.lo[0] || position[i] > p.hi[0]) continue
      if (position[j] < p.lo[1] || position[j] > p.hi[1]) continue
      if (best && best.t <= t) continue
      const normal = { x: 0, y: 0, z: 0 }
      normal[p.axis] = f > p.at ? 1 : -1
      best = { t, position, normal }
    }
    return best && { position: best.position, normal: best.normal }
  }

/** touches is whether a sphere of radius r at pos reaches a held rectangle. */
function touches(surfaces: readonly Surface[], pos: Vec, r: number): boolean {
  return surfaces.some((s) => {
    const { u, v } = planeAxes(s.normal)
    const away = {
      x: pos.x - s.centre.x,
      y: pos.y - s.centre.y,
      z: pos.z - s.centre.z,
    }
    const dist =
      pos.x * s.normal.x + pos.y * s.normal.y + pos.z * s.normal.z - s.distance
    const a = away.x * u.x + away.y * u.y + away.z * u.z
    const b = away.x * v.x + away.y * v.y + away.z * v.z
    const outA = Math.max(0, Math.abs(a) - s.half[0])
    const outB = Math.max(0, Math.abs(b) - s.half[1])
    return Math.hypot(dist, outA, outB) < r
  })
}

/**
 * fly moves a body in a straight line at 64 frames a second, preparing the
 * tracker each frame, and reports whether it reached a held rectangle,
 * checked at 16 points along each frame's move.
 */
function fly(
  tracker: SurfaceTracker,
  start: Vec,
  velocity: Vec,
  frames: number,
  r = 8,
): boolean {
  let touched = false
  let pos = start
  for (let i = 0; i < frames; i++) {
    tracker.prepare(pos, velocity, r)
    for (let k = 1; k <= 16; k++) {
      const at = {
        x: pos.x + (velocity.x * k) / 1024,
        y: pos.y + (velocity.y * k) / 1024,
        z: pos.z + (velocity.z * k) / 1024,
      }
      if (touches(tracker.surfaces, at, r)) touched = true
    }
    pos = {
      x: pos.x + velocity.x / 64,
      y: pos.y + velocity.y / 64,
      z: pos.z + velocity.z / 64,
    }
  }
  return touched
}

/** holed is a 4000-unit floor at z 0 with a hole from (x0, y0) to (x1, y1). */
const holed = (
  x0: number,
  y0: number,
  x1: number,
  y1: number,
): readonly Panel[] => [
  { axis: 'z', at: 0, lo: [-2000, -2000], hi: [x0, 2000] },
  { axis: 'z', at: 0, lo: [x1, -2000], hi: [2000, 2000] },
  { axis: 'z', at: 0, lo: [x0, -2000], hi: [x1, y0] },
  { axis: 'z', at: 0, lo: [x0, y1], hi: [x1, 2000] },
]

/** slottedWall is a wall at x 0 with a vertical slot centred on y 0. */
const slottedWall = (width: number): readonly Panel[] => [
  { axis: 'x', at: 0, lo: [-2000, -1000], hi: [-width / 2, 1000] },
  { axis: 'x', at: 0, lo: [width / 2, -1000], hi: [2000, 1000] },
]

const wholeFloor: readonly Panel[] = [
  { axis: 'z', at: 0, lo: [-4000, -4000], hi: [4000, 4000] },
]

const still = { x: 0, y: 0, z: 0 }

describe('surface holes and gaps', () => {
  it('opens a hole a held floor covered before a body dives through it', () => {
    const ray = panelRay(holed(300, -100, 500, 100))
    const tracker = new SurfaceTracker({ ray })
    tracker.prepare({ x: 0, y: 0, z: 20 }, still, 8)
    // Measured from x 0, the probes step over the hole and cover it.
    expect(touches(tracker.surfaces, { x: 400, y: 0, z: 4 }, 8)).toBe(true)

    const dive = { x: 0, y: 0, z: -600 }
    expect(fly(tracker, { x: 400, y: 0, z: 60 }, dive, 12)).toBe(false)
    // The floor beside the hole is still held, cut at the hole's edge.
    expect(touches(tracker.surfaces, { x: 250, y: 0, z: 4 }, 8)).toBe(true)
    const edge = Math.max(
      ...tracker.surfaces.map((s) => s.centre.x + s.half[0]),
    )
    expect(edge).toBeLessThanOrEqual(300)
    expect(edge).toBeGreaterThan(298)
  })

  it('keeps a hole open when the floor beyond it is measured again', () => {
    const ray = panelRay(holed(300, -100, 500, 100))
    const tracker = new SurfaceTracker({ ray })
    tracker.prepare({ x: 0, y: 0, z: 20 }, still, 8)
    fly(tracker, { x: 400, y: 0, z: 60 }, { x: 0, y: 0, z: -600 }, 2)
    // Hover over the far floor, then cross back over the hole low.
    fly(tracker, { x: 700, y: 0, z: 20 }, still, 2)
    const back = { x: 100, y: 0, z: -600 }
    expect(fly(tracker, { x: 350, y: 0, z: 40 }, back, 10)).toBe(false)
  })

  it('opens a slot in a wall wider than the body', () => {
    const tracker = new SurfaceTracker({ ray: panelRay(slottedWall(40)) })
    tracker.prepare({ x: -30, y: -200, z: 0 }, still, 8)
    // Measured from y -200, the probes step over the slot and cover it.
    expect(touches(tracker.surfaces, { x: -4, y: 0, z: 0 }, 8)).toBe(true)

    const through = { x: 400, y: 0, z: 0 }
    expect(fly(tracker, { x: -100, y: 0, z: 0 }, through, 32)).toBe(false)
  })

  it('keeps a slot narrower than the body closed to it', () => {
    const tracker = new SurfaceTracker({ ray: panelRay(slottedWall(12)) })
    tracker.prepare({ x: -30, y: -200, z: 0 }, still, 8)
    const through = { x: 400, y: 0, z: 0 }
    expect(fly(tracker, { x: -100, y: 0, z: 0 }, through, 32)).toBe(true)
  })

  it('opens holes the body fits wherever the floor was first measured', () => {
    // A fixed-seed sweep: hole size and place, the first hit, the dive.
    let seed = 12345
    const rnd = (): number => {
      seed = (seed * 1103515245 + 12345) & 0x7fffffff
      return seed / 0x7fffffff
    }
    const r = 8
    for (let n = 0; n < 300; n++) {
      const w = 2 * r + 2 + rnd() * 300
      const h = 2 * r + 2 + rnd() * 300
      const x0 = -500 + rnd() * 1000
      const y0 = -500 + rnd() * 1000
      const tracker = new SurfaceTracker({
        ray: panelRay(holed(x0, y0, x0 + w, y0 + h)),
      })
      let mx: number
      let my: number
      do {
        mx = -1500 + rnd() * 3000
        my = -1500 + rnd() * 3000
      } while (
        mx > x0 - 20 &&
        mx < x0 + w + 20 &&
        my > y0 - 20 &&
        my < y0 + h + 20
      )
      tracker.prepare({ x: mx, y: my, z: 20 }, still, r)

      // Straight down through a point where the body fits, from 40-340 up.
      const cx = x0 + r + 1 + rnd() * (w - 2 * r - 2)
      const cy = y0 + r + 1 + rnd() * (h - 2 * r - 2)
      const speed = 200 + rnd() * 1200
      const top = 40 + rnd() * 300
      const frames = Math.ceil(((top + 3 * r) / speed) * 64)
      const dive = { x: 0, y: 0, z: -speed }
      expect(fly(tracker, { x: cx, y: cy, z: top }, dive, frames, r)).toBe(
        false,
      )
    }
  })

  it('never cuts a whole floor that a body skims', () => {
    const tracker = new SurfaceTracker({ ray: panelRay(wholeFloor) })
    let pos = { x: -1000, y: 0, z: 30 }
    const velocity = { x: 700, y: 150, z: -20 }
    for (let i = 0; i < 96; i++) {
      tracker.prepare(pos, velocity, 8)
      pos = {
        x: pos.x + velocity.x / 64,
        y: pos.y + velocity.y / 64,
        z: pos.z + velocity.z / 64,
      }
      const below = { x: pos.x, y: pos.y, z: 4 }
      expect(touches(tracker.surfaces, below, 8)).toBe(true)
    }
  })

  it('keeps a rectangle when a ray misses because it starts in solid', () => {
    const trace = panelRay(wholeFloor)
    let stuck = false
    // A long ray from a stuck body finds nothing, as a trace that starts in
    // solid does; the short probes across the plane still work.
    const ray: SurfaceRay = (from, to) => {
      const length = Math.hypot(to.x - from.x, to.y - from.y, to.z - from.z)
      return stuck && length > 20 ? undefined : trace(from, to)
    }
    const tracker = new SurfaceTracker({ ray })
    tracker.prepare({ x: 0, y: 0, z: 20 }, still, 8)
    const held = tracker.surfaces
    stuck = true
    const down = { x: 0, y: 0, z: -300 }
    expect(tracker.prepare({ x: 0, y: 0, z: 20 }, down, 8)).toBe(false)
    expect(tracker.surfaces).toBe(held)
  })
})
