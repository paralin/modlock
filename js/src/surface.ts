// Local map surfaces traced around a moving body.
//
// A movement step module runs on both the server and a predicting client with
// no direct access to the map's collision mesh. SurfaceTracker traces ahead of
// a body on the server, measures each flat surface it meets into a bounded
// rectangle whose geometry depends only on the surface, and keeps a small set
// of nearby rectangles stable across frames so a predicting client holds each
// surface before contact without unnecessary block churn.

import { Layers } from './bits.js'
import { trace, type Vector } from './host.gen.js'

/** Surface is a measured flat rectangle on a solid map surface. */
export interface Surface {
  readonly normal: Vector
  readonly distance: number
  readonly centre: Vector
  readonly half: readonly [number, number]
}

/** SurfaceRayHit is where a ray met a solid surface and its unit normal. */
export interface SurfaceRayHit {
  readonly position: Vector
  readonly normal: Vector
}

/** SurfaceRay casts a ray; undefined when clear or starting inside solid. */
export type SurfaceRay = (from: Vector, to: Vector) => SurfaceRayHit | undefined

/** SurfaceRayOptions configures worldRay's collision layers. */
export interface SurfaceRayOptions {
  /** layers to collide with; defaults to Layers.solid. */
  readonly layers?: bigint
  /** layers to exclude; defaults to Layers.player | Layers.npc. */
  readonly exclude?: bigint
}

/** NearestSurfaceOptions configures nearestSurface. */
export interface NearestSurfaceOptions extends SurfaceRayOptions {
  /** ray overrides the game trace, for tests. */
  readonly ray?: SurfaceRay
}

/** SurfaceTrackerOptions configures SurfaceTracker. */
export interface SurfaceTrackerOptions extends SurfaceRayOptions {
  /** ray overrides the game trace, for tests. */
  readonly ray?: SurfaceRay
  /** maxSurfaces is the most rectangles held at once (default 6). */
  readonly maxSurfaces?: number
  /** lookahead is how many seconds of motion the fan rays reach (default 0.5). */
  readonly lookahead?: number
  /** near is the minimum reach past radius even at rest, in units (default 40). */
  readonly near?: number
  /** fanAngle is the half-angle around velocity for the four fan rays, in radians (default 0.35). */
  readonly fanAngle?: number
  /** maxHalf is the largest half-extent measured from a hit, in units (default 4096). */
  readonly maxHalf?: number
  /** probeFirst is the first probe step from a hit, in units (default 32). */
  readonly probeFirst?: number
  /** probeResolution is the finest edge resolution, in units (default 16). */
  readonly probeResolution?: number
  /** probeLift is how far off the plane each probe ray starts and ends (default 8). */
  readonly probeLift?: number
  /** measuresPerFrame caps new surfaces measured in one prepare() call (default 2). */
  readonly measuresPerFrame?: number
  /** hitSlack is how far past a held rectangle's edge a hit still counts as it (default 4). */
  readonly hitSlack?: number
  /** normalizeNormal maps a traced normal to the unit normal the consumer stores. */
  readonly normalizeNormal?: (normal: Vector) => Vector
}

const AXES: readonly Vector[] = [
  { x: 1, y: 0, z: 0 },
  { x: -1, y: 0, z: 0 },
  { x: 0, y: 1, z: 0 },
  { x: 0, y: -1, z: 0 },
  { x: 0, y: 0, z: 1 },
  { x: 0, y: 0, z: -1 },
]

const INV_SQRT3 = 1 / Math.sqrt(3)
const PROXIMITY_DIRS: readonly Vector[] = [
  ...AXES,
  { x: -INV_SQRT3, y: -INV_SQRT3, z: -INV_SQRT3 },
  { x: -INV_SQRT3, y: -INV_SQRT3, z: INV_SQRT3 },
  { x: -INV_SQRT3, y: INV_SQRT3, z: -INV_SQRT3 },
  { x: -INV_SQRT3, y: INV_SQRT3, z: INV_SQRT3 },
  { x: INV_SQRT3, y: -INV_SQRT3, z: -INV_SQRT3 },
  { x: INV_SQRT3, y: -INV_SQRT3, z: INV_SQRT3 },
  { x: INV_SQRT3, y: INV_SQRT3, z: -INV_SQRT3 },
  { x: INV_SQRT3, y: INV_SQRT3, z: INV_SQRT3 },
]

const dot = (a: Vector, b: Vector): number => a.x * b.x + a.y * b.y + a.z * b.z

const cross = (a: Vector, b: Vector): Vector => ({
  x: a.y * b.z - a.z * b.y,
  y: a.z * b.x - a.x * b.z,
  z: a.x * b.y - a.y * b.x,
})

const normalize = (a: Vector): Vector => {
  const n = Math.hypot(a.x, a.y, a.z)
  return n > 1e-9 ? { x: a.x / n, y: a.y / n, z: a.z / n } : a
}

const apart = (a: Vector, b: Vector): number =>
  Math.hypot(a.x - b.x, a.y - b.y, a.z - b.z)

const coplanar = (n: Vector, d: number, m: Vector, e: number): boolean =>
  dot(n, m) >= 0.9995 && Math.abs(d - e) < 0.5

/** worldRay returns a SurfaceRay backed by Modlock's trace host call. */
export function worldRay({
  layers = Layers.solid,
  exclude = Layers.player | Layers.npc,
}: SurfaceRayOptions = {}): SurfaceRay {
  return (from, to) => {
    const hit = trace({ start: from, end: to, layers, exclude })
    if (!hit || hit.startSolid) return undefined
    return { position: hit.position, normal: hit.normal }
  }
}

/**
 * planeAxes returns the in-plane unit axes u and v for a plane with unit
 * normal n: u is horizontal unless the plane is nearly level, where it aligns
 * with world +x.
 */
export function planeAxes(normal: Vector): {
  readonly u: Vector
  readonly v: Vector
} {
  const ref: Vector =
    Math.abs(normal.z) < 0.9 ? { x: 0, y: 0, z: 1 } : { x: 0, y: 1, z: 0 }
  const u = normalize(cross(ref, normal))
  return { u, v: cross(normal, u) }
}

function surfaceOffsets(
  surface: Surface,
  point: Vector,
): { readonly normal: number; readonly u: number; readonly v: number } {
  const { u, v } = planeAxes(surface.normal)
  const away: Vector = {
    x: point.x - surface.centre.x,
    y: point.y - surface.centre.y,
    z: point.z - surface.centre.z,
  }
  return {
    normal: dot(point, surface.normal) - surface.distance,
    u: Math.max(0, Math.abs(dot(away, u)) - surface.half[0]),
    v: Math.max(0, Math.abs(dot(away, v)) - surface.half[1]),
  }
}

/** surfaceDistance is the shortest distance in units from point to surface. */
export function surfaceDistance(surface: Surface, point: Vector): number {
  const o = surfaceOffsets(surface, point)
  return Math.hypot(o.normal, o.u, o.v)
}

/**
 * nearestSurface casts fourteen rays (six axes and eight corners) from point
 * up to range units and returns the nearest solid surface distance, or
 * undefined when clear.
 */
export function nearestSurface(
  from: Vector,
  range: number,
  options: NearestSurfaceOptions = {},
): number | undefined {
  const ray = options.ray ?? worldRay(options)
  let best: number | undefined
  for (const dir of PROXIMITY_DIRS) {
    const hit = ray(from, {
      x: from.x + dir.x * range,
      y: from.y + dir.y * range,
      z: from.z + dir.z * range,
    })
    if (!hit) continue
    const d = apart(hit.position, from)
    if (d < range - 0.01 && (best === undefined || d < best)) best = d
  }
  return best
}

interface Hit extends SurfaceRayHit {
  readonly distance: number
}

function fan(dir: Vector, angle: number): readonly Vector[] {
  // Build an orthonormal basis around dir, then tilt along each side.
  const ref: Vector =
    Math.abs(dir.z) < 0.9 ? { x: 0, y: 0, z: 1 } : { x: 1, y: 0, z: 0 }
  const a = normalize(cross(dir, ref))
  const b = cross(dir, a)
  const c = Math.cos(angle)
  const s = Math.sin(angle)
  const tilt = (side: Vector, sign: number): Vector => ({
    x: dir.x * c + side.x * s * sign,
    y: dir.y * c + side.y * s * sign,
    z: dir.z * c + side.z * s * sign,
  })
  return [dir, tilt(a, 1), tilt(a, -1), tilt(b, 1), tilt(b, -1)]
}

/**
 * SurfaceTracker maintains a bounded set of measured flat surface rectangles
 * around a moving body so a server-traced physics step can send stable local
 * geometry to a predicting client ahead of contact.
 */
export class SurfaceTracker {
  /** surfaces currently held, at most maxSurfaces, immutable per entry. */
  surfaces: readonly Surface[] = []
  /** traces cast since the caller last cleared this counter. */
  traces = 0

  private readonly ray: SurfaceRay
  private readonly maxSurfaces: number
  private readonly lookahead: number
  private readonly near: number
  private readonly fanAngle: number
  private readonly maxHalf: number
  private readonly probeFirst: number
  private readonly probeResolution: number
  private readonly probeLift: number
  private readonly measuresPerFrame: number
  private readonly hitSlack: number
  private readonly normalizeNormal: (normal: Vector) => Vector

  constructor(options: SurfaceTrackerOptions = {}) {
    // Store the ray source and tracking limits.
    this.ray = options.ray ?? worldRay(options)
    this.maxSurfaces = options.maxSurfaces ?? 6
    this.lookahead = options.lookahead ?? 0.5
    this.near = options.near ?? 40
    this.fanAngle = options.fanAngle ?? 0.35
    this.normalizeNormal = options.normalizeNormal ?? normalize

    // Store the rectangle probing bounds and per-frame budget.
    this.maxHalf = options.maxHalf ?? 4096
    this.probeFirst = options.probeFirst ?? 32
    this.probeResolution = options.probeResolution ?? 16
    this.probeLift = options.probeLift ?? 8
    this.measuresPerFrame = options.measuresPerFrame ?? 2
    this.hitSlack = options.hitSlack ?? 4
  }

  /**
   * prepare casts this frame's lookahead fan and six axis rays around center,
   * measures up to measuresPerFrame newly seen surfaces into rectangles, and
   * returns true if surfaces changed.
   */
  prepare(center: Vector, velocity: Vector, radius: number): boolean {
    // Cast the lookahead fan along velocity and the six axis rays.
    const speed = Math.hypot(velocity.x, velocity.y, velocity.z)
    const reach = speed * this.lookahead
    const hits: Hit[] = []
    if (speed > 1e-6) {
      const dir: Vector = {
        x: velocity.x / speed,
        y: velocity.y / speed,
        z: velocity.z / speed,
      }
      for (const d of fan(dir, this.fanAngle)) {
        this.cast(hits, center, d, radius + reach + this.near)
      }
    }
    for (const axis of AXES) {
      this.cast(hits, center, axis, radius + this.near + reach * 0.25)
    }
    hits.sort((a, b) => a.distance - b.distance)

    // Measure the nearest unseen surfaces up to measuresPerFrame.
    let measured = 0
    let changed = false
    for (const hit of hits) {
      if (measured >= this.measuresPerFrame) break
      if (this.surfaces.some((s) => this.holdsHit(s, hit))) continue
      const slot = this.slotFor(center, hit.distance)
      if (slot === undefined) continue
      measured++
      const next = [...this.surfaces]
      next[slot] = this.measure(hit)
      this.surfaces = next
      changed = true
    }
    return changed
  }

  /** clear forgets every held surface (for example after a teleport). */
  clear(): void {
    this.surfaces = []
  }

  private holdsHit(surface: Surface, hit: Hit): boolean {
    const n = this.normalizeNormal(hit.normal)
    if (!coplanar(surface.normal, surface.distance, n, dot(hit.position, n))) {
      return false
    }
    const o = surfaceOffsets(surface, hit.position)
    return o.u <= this.hitSlack && o.v <= this.hitSlack
  }

  private slotFor(center: Vector, distance: number): number | undefined {
    // Prefer a free slot; otherwise evict the farthest surface if farther.
    if (this.surfaces.length < this.maxSurfaces) return this.surfaces.length
    let slot: number | undefined
    let farthest = distance
    this.surfaces.forEach((s, i) => {
      const d = surfaceDistance(s, center)
      if (d > farthest) {
        farthest = d
        slot = i
      }
    })
    return slot
  }

  private measure(hit: Hit): Surface {
    // Probe outward along all four in-plane directions from the hit point.
    const n = this.normalizeNormal(hit.normal)
    const d = dot(hit.position, n)
    const { u, v } = planeAxes(n)
    const along = (dir: Vector, sign: number): number =>
      this.extent(hit.position, n, d, {
        x: dir.x * sign,
        y: dir.y * sign,
        z: dir.z * sign,
      })
    const uPlus = along(u, 1)
    const uMinus = along(u, -1)
    const vPlus = along(v, 1)
    const vMinus = along(v, -1)

    // Center the rectangle on the measured span.
    const du = (uPlus - uMinus) / 2
    const dv = (vPlus - vMinus) / 2
    const p = hit.position
    return {
      normal: n,
      distance: d,
      centre: {
        x: p.x + u.x * du + v.x * dv,
        y: p.y + u.y * du + v.y * dv,
        z: p.z + u.z * du + v.z * dv,
      },
      half: [(uPlus + uMinus) / 2, (vPlus + vMinus) / 2],
    }
  }

  private extent(point: Vector, n: Vector, d: number, dir: Vector): number {
    // Test whether the surface continues at distance s along dir.
    const on = (s: number): boolean => {
      // Cast a short ray across the plane at the probe point.
      const qx = point.x + dir.x * s
      const qy = point.y + dir.y * s
      const qz = point.z + dir.z * s
      this.traces++
      const h = this.ray(
        {
          x: qx + n.x * this.probeLift,
          y: qy + n.y * this.probeLift,
          z: qz + n.z * this.probeLift,
        },
        {
          x: qx - n.x * this.probeLift,
          y: qy - n.y * this.probeLift,
          z: qz - n.z * this.probeLift,
        },
      )
      if (!h) return false
      const m = this.normalizeNormal(h.normal)
      return coplanar(n, d, m, dot(h.position, m))
    }

    // Step outward by powers of two until leaving the surface.
    let good = 0
    let bad = 0
    for (let s = this.probeFirst; s <= this.maxHalf && bad === 0; s *= 2) {
      if (on(s)) good = s
      else bad = s
    }
    if (bad === 0) return good

    // Refine the edge with probeResolution near the hit and 12.5% relative
    // tolerance on wide surfaces so large walls cap binary search at ~3 steps.
    const tol = Math.max(this.probeResolution, good * 0.125)
    while (bad - good > tol) {
      const mid = (good + bad) / 2
      if (on(mid)) good = mid
      else bad = mid
    }
    return good
  }

  private cast(hits: Hit[], from: Vector, dir: Vector, length: number): void {
    this.traces++
    const hit = this.ray(from, {
      x: from.x + dir.x * length,
      y: from.y + dir.y * length,
      z: from.z + dir.z * length,
    })
    if (hit) hits.push({ ...hit, distance: apart(hit.position, from) })
  }
}
