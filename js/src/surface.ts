// Local map surfaces traced around a moving body.
//
// A movement step module runs on both the server and a predicting client with
// no direct access to the map's collision mesh. SurfaceTracker traces ahead of
// a body on the server, measures each flat surface it meets into a bounded
// rectangle whose geometry depends only on the surface, and keeps a small set
// of nearby rectangles stable across frames so a predicting client holds each
// surface before contact without unnecessary block churn.
//
// Measuring probes a surface along four lines from the hit, so a hole or a gap
// that falls between two probes is covered by the rectangle. Every frame the
// tracker checks its held rectangles against the rays it has already cast: a
// ray that crosses a rectangle where no surface is (confirmed by one short
// probe there) proves the rectangle covers air, and the tracker cuts it back
// to the surface's real edge on the side of a point known to be on it. The air
// points are kept, so a rectangle measured later on that plane is cut too.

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
  /**
   * fanAngle is the half-angle around velocity for the four fan rays, in
   * radians (default 0.35).
   */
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
  /**
   * hitSlack is how far past a held rectangle's edge a hit still counts as it
   * (default 4).
   */
  readonly hitSlack?: number
  /**
   * trimsPerFrame caps held rectangles cut back to an edge in one prepare()
   * call (default 2).
   */
  readonly trimsPerFrame?: number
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
    const result = trace({ start: from, end: to, layers, exclude })
    if (!result || !('hit' in result) || result.hit.startSolid) return undefined
    return { position: result.hit.position, normal: result.hit.normal }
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

/** Cast is one ray of a frame: its start, unit direction, length and hit. */
interface Cast {
  readonly from: Vector
  readonly dir: Vector
  readonly length: number
  readonly hit: Hit | undefined
}

/** Air is a point on a plane where a ray and a probe found no surface. */
interface Air {
  readonly point: Vector
  readonly normal: Vector
  readonly distance: number
}

/** Held is a surface and a point known to lie on it (a hit or a probe). */
interface Held {
  readonly surface: Surface
  readonly anchor: Vector
}

/** kMaxAir is how many air points the tracker remembers. */
const kMaxAir = 32

/**
 * kTrimResolution is how finely a cut finds the surface's edge, in units: fine
 * enough that a gap narrower than the body stays closed to it.
 */
const kTrimResolution = 1

/** kGraze is the least |cos| between a ray and a normal for a crossing. */
const kGraze = 0.05

const along = (from: Vector, dir: Vector, s: number): Vector => ({
  x: from.x + dir.x * s,
  y: from.y + dir.y * s,
  z: from.z + dir.z * s,
})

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
  private readonly trimsPerFrame: number
  private readonly normalizeNormal: (normal: Vector) => Vector
  /** anchors[i] is a point known to lie on surfaces[i]. */
  private anchors: readonly Vector[] = []
  /** air is the points found clear on a plane, newest last. */
  private air: Air[] = []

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
    this.trimsPerFrame = options.trimsPerFrame ?? 2
  }

  /**
   * prepare casts this frame's lookahead fan and six axis rays around center,
   * cuts back up to trimsPerFrame held rectangles that a ray proved cover air,
   * measures up to measuresPerFrame newly seen surfaces into rectangles, and
   * returns true if surfaces changed.
   */
  prepare(center: Vector, velocity: Vector, radius: number): boolean {
    // Cast the lookahead fan along velocity and the six axis rays.
    const speed = Math.hypot(velocity.x, velocity.y, velocity.z)
    const reach = speed * this.lookahead
    const casts: Cast[] = []
    if (speed > 1e-6) {
      const dir: Vector = {
        x: velocity.x / speed,
        y: velocity.y / speed,
        z: velocity.z / speed,
      }
      for (const d of fan(dir, this.fanAngle)) {
        casts.push(this.cast(center, d, radius + reach + this.near))
      }
    }
    for (const axis of AXES) {
      casts.push(this.cast(center, axis, radius + this.near + reach * 0.25))
    }

    // Cut back the held rectangles a ray crossed where there is no surface.
    let changed = this.trimHeld(casts)

    // Measure the nearest unseen surfaces up to measuresPerFrame.
    const hits = casts.flatMap((c) => (c.hit ? [c.hit] : []))
    hits.sort((a, b) => a.distance - b.distance)
    let measured = 0
    for (const hit of hits) {
      if (measured >= this.measuresPerFrame) break
      if (this.surfaces.some((s) => this.holdsHit(s, hit))) continue
      const slot = this.slotFor(center, hit.distance)
      if (slot === undefined) continue
      measured++
      const held = this.cutByAir({
        surface: this.measure(hit),
        anchor: hit.position,
      })
      if (!held) continue
      this.hold(slot, held)
      changed = true
    }
    return changed
  }

  /** clear forgets every held surface and air point (after a teleport). */
  clear(): void {
    this.surfaces = []
    this.anchors = []
    this.air = []
  }

  /**
   * trimHeld checks each held rectangle against this frame's rays. Where a ray
   * crossed a rectangle's front face inside it and went on past without
   * meeting anything there, one short probe across the plane at the crossing
   * confirms the air (a ray that starts inside solid also returns no hit), and
   * the rectangle is cut back to the surface's edge, or dropped.
   */
  private trimHeld(casts: readonly Cast[]): boolean {
    let checks = 0
    let changed = false
    for (const c of casts) {
      for (let i = 0; i < this.surfaces.length; i++) {
        if (checks >= this.trimsPerFrame) return changed
        const s = this.surfaces[i]
        const p = s && this.crossing(c, s)
        if (!s || !p) continue
        checks++
        if (this.onSurface(p, s.normal, s.distance)) continue
        this.remember({ point: p, normal: s.normal, distance: s.distance })
        const held = this.cutByAir({
          surface: s,
          anchor: this.anchors[i] ?? s.centre,
        })
        this.hold(i, held)
        if (!held) i--
        changed = true
      }
    }
    return changed
  }

  /**
   * hold replaces slot i (or appends at surfaces.length) with held, or drops
   * slot i when held is undefined. It copies both arrays, since consumers
   * compare surfaces by identity to see a change.
   */
  private hold(i: number, held: Held | undefined): void {
    // Copy both arrays, then place or drop the slot in each.
    const surfaces = [...this.surfaces]
    const anchors = [...this.anchors]
    if (held) {
      surfaces[i] = held.surface
      anchors[i] = held.anchor
    } else {
      surfaces.splice(i, 1)
      anchors.splice(i, 1)
    }
    this.surfaces = surfaces
    this.anchors = anchors
  }

  /**
   * crossing is where a ray passed through a surface's rectangle from its front
   * without meeting anything there, or undefined. A hit within hitSlack of the
   * plane (along the ray) counts as meeting it.
   */
  private crossing(c: Cast, s: Surface): Vector | undefined {
    // Find where the ray reaches the plane from its front, within its length.
    const cos = dot(c.dir, s.normal)
    if (cos > -kGraze) return undefined
    const height = dot(c.from, s.normal) - s.distance
    if (height <= 0) return undefined
    const t = height / -cos
    if (t > c.length) return undefined

    // A hit at the plane or before it means the surface is there.
    if (c.hit && c.hit.distance <= t + this.hitSlack / -cos) return undefined

    // Count the crossing only inside the rectangle.
    const p = along(c.from, c.dir, t)
    const o = surfaceOffsets(s, p)
    return o.u > 0 || o.v > 0 ? undefined : p
  }

  /** remember keeps an air point, forgetting the oldest past kMaxAir. */
  private remember(a: Air): void {
    this.air.push(a)
    if (this.air.length > kMaxAir) this.air.shift()
  }

  /**
   * cutByAir cuts a held surface back until it covers none of the remembered
   * air points on its plane; undefined when nothing of it is left.
   */
  private cutByAir(held: Held): Held | undefined {
    let h: Held | undefined = held
    for (const a of this.air) {
      if (!h) return undefined
      const s: Surface = h.surface
      if (!coplanar(s.normal, s.distance, a.normal, a.distance)) continue
      const o = surfaceOffsets(s, a.point)
      if (o.u > 0 || o.v > 0) continue
      h = this.cut(h, a.point)
    }
    return h
  }

  /**
   * cut is a held surface cut back so it no longer covers the air point p:
   * along u or along v, whichever edge lies nearer p (the surface beside the
   * air is what a body passing there meets), at the surface's real edge
   * between p and the anchor's side, found by probing from p toward that side.
   * The anchor moves to the edge when the cut leaves it outside. undefined when
   * neither cut leaves any surface.
   */
  private cut(held: Held, p: Vector): Held | undefined {
    // Place p and the anchor on the rectangle's own axes.
    const s = held.surface
    const { u, v } = planeAxes(s.normal)
    const local = (q: Vector): [number, number] => {
      const away: Vector = {
        x: q.x - s.centre.x,
        y: q.y - s.centre.y,
        z: q.z - s.centre.z,
      }
      return [dot(away, u), dot(away, v)]
    }
    const at = local(p)
    const anchorAt = local(held.anchor)
    const axes = [u, v] as const

    // Try a cut along each axis; keep the one whose edge lies nearest p.
    let best: { held: Held; edge: number; area: number } | undefined
    for (const k of [0, 1] as const) {
      // Find the surface's edge from p toward the anchor's side.
      const toward = anchorAt[k] - at[k]
      if (Math.abs(toward) < this.probeResolution) continue
      const sign = toward > 0 ? 1 : -1
      const dir: Vector = {
        x: axes[k].x * sign,
        y: axes[k].y * sign,
        z: axes[k].z * sign,
      }
      const span = s.half[k] - at[k] * sign
      const edge = this.edgeFrom(p, s.normal, s.distance, dir, span)
      if (edge === undefined) continue

      // Keep the side from the edge to the far bound, away from p.
      const lo = sign > 0 ? at[k] + edge : -s.half[k]
      const hi = sign > 0 ? s.half[k] : at[k] - edge
      if (hi - lo <= 0) continue
      const mid = (lo + hi) / 2
      const kept = (hi - lo) / 2
      const half: [number, number] =
        k === 0 ? [kept, s.half[1]] : [s.half[0], kept]
      const area = half[0] * half[1]
      if (
        best &&
        (best.edge < edge || (best.edge === edge && best.area >= area))
      ) {
        continue
      }
      const surface: Surface = {
        normal: s.normal,
        distance: s.distance,
        centre: along(s.centre, axes[k], mid),
        half,
      }
      const anchor =
        anchorAt[k] >= lo && anchorAt[k] <= hi
          ? held.anchor
          : along(p, dir, edge)
      best = { held: { surface, anchor }, edge, area }
    }
    return best?.held
  }

  /**
   * edgeFrom is how far from the air point p along dir the surface starts:
   * stepping out by powers of two from probeResolution up to span, then
   * refined to kTrimResolution, always ending on a probe that found the
   * surface; undefined when no probe within span finds it.
   */
  private edgeFrom(
    p: Vector,
    n: Vector,
    d: number,
    dir: Vector,
    span: number,
  ): number | undefined {
    // Step out until a probe finds the surface.
    if (!(span >= kTrimResolution)) return undefined
    let off = 0
    let on = 0
    for (let s = this.probeResolution; on === 0; s *= 2) {
      const step = Math.min(s, span)
      if (this.onSurface(along(p, dir, step), n, d)) on = step
      else if (step >= span) return undefined
      else off = step
    }

    // Halve the gap between the last miss and the first find.
    while (on - off > kTrimResolution) {
      const mid: number = (on + off) / 2
      if (this.onSurface(along(p, dir, mid), n, d)) on = mid
      else off = mid
    }
    return on
  }

  /** onSurface is whether a short ray across the plane at q meets it. */
  private onSurface(q: Vector, n: Vector, d: number): boolean {
    // Cast a short ray across the plane at q.
    this.traces++
    const h = this.ray(
      along(q, n, this.probeLift),
      along(q, n, -this.probeLift),
    )
    if (!h) return false

    // It meets the plane when what it hit lies on it.
    const m = this.normalizeNormal(h.normal)
    return coplanar(n, d, m, dot(h.position, m))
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
    const on = (s: number): boolean =>
      this.onSurface(along(point, dir, s), n, d)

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

  private cast(from: Vector, dir: Vector, length: number): Cast {
    this.traces++
    const hit = this.ray(from, along(from, dir, length))
    return {
      from,
      dir,
      length,
      hit: hit ? { ...hit, distance: apart(hit.position, from) } : undefined,
    }
  }
}
