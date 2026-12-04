import { describe, expect, it } from 'bun:test'
import {
  nearestSurface,
  planeAxes,
  surfaceDistance,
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
