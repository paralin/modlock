// Model sequences run in the engine. Scalar tracks let a mod animate local
// offsets from the same clock or control value for every part of a rig.
import { fireInput, type WorldObject } from './host.gen.js'

/** Play a named sequence embedded in a stock or custom compiled model.
 * Call once on entry to a pose. Success means the entity accepted the
 * input, not that its model contains the sequence. */
export function playModelAnimation(
  model: Pick<WorldObject, 'entity'>,
  sequence: string,
  mode: 'once' | 'loop' = 'once',
): boolean {
  if (!sequence.trim()) return false
  const handle = model.entity()
  return (
    handle !== undefined &&
    fireInput(
      handle,
      mode === 'loop' ? 'SetAnimationLooping' : 'SetAnimationNotLooping',
      { text: sequence },
    )
  )
}

/** Build a smooth scalar animation. Keys are [time, value] in increasing
 * order. Sample with elapsed seconds or a control such as a rudder angle.
 * Hold endpoints and ease to rest at each key without overshooting. */
export function animationTrack(
  keys: readonly (readonly [number, number])[],
): (time: number) => number {
  // Copy the keys so later edits cannot invalidate the sample intervals.
  const points: { time: number; value: number }[] = []
  let last = -Infinity
  for (const [time, value] of keys) {
    if (!Number.isFinite(time) || !Number.isFinite(value) || time <= last)
      throw new Error(
        'Animation keys must be finite and strictly increasing in time',
      )
    points.push({ time, value })
    last = time
  }

  // Clamp at the ends and ease within the enclosing interval.
  const first = points[0]
  if (!first) throw new Error('An animation needs at least one key')
  return (time) => {
    if (!(time > first.time)) return first.value
    let a = first
    for (const b of points) {
      if (time < b.time) {
        const t = (time - a.time) / (b.time - a.time)
        return a.value + (b.value - a.value) * t * t * (3 - 2 * t)
      }
      a = b
    }
    return a.value
  }
}
