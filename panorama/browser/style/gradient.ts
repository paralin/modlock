// Panorama writes a gradient as gradient( linear, ... ) or gradient( radial,
// ... ), with its own color stops. It blends between two colors in linear
// light, and between more by their encoded values unless one is translucent.

import {
  type Color,
  formatColor,
  matched,
  mix,
  mixEncoded,
  parseColor,
  toEncoded,
  toLinear,
} from './color.js'

/** Stop is one color of a gradient, at a share of the way along it. */
interface Stop {
  readonly at: number
  readonly color: Color
}

/** Gradient is a Panorama gradient, its points in percents of the panel. */
type Gradient =
  | {
      readonly kind: 'linear'
      readonly from: readonly [number, number]
      readonly to: readonly [number, number]
      readonly stops: readonly Stop[]
    }
  | {
      readonly kind: 'radial'
      readonly center: string
      readonly radii: string
      readonly stops: readonly Stop[]
    }

/** steps is how many colors stand in for the blend between two stops. */
const steps = 8

/** parseGradient reads a gradient(), or returns null for any other value. */
export function parseGradient(value: string): Gradient | null {
  // A linear gradient has two end points, then the stops.
  const linear =
    /^gradient\(\s*linear,\s*(\S+)\s+(\S+),\s*(\S+)\s+(\S+),\s*(.*)\)$/s.exec(
      value.trim(),
    )
  if (linear) {
    const [, x1 = '', y1 = '', x2 = '', y2 = '', stops = ''] = linear
    return {
      kind: 'linear',
      from: [parseFloat(x1), parseFloat(y1)],
      to: [parseFloat(x2), parseFloat(y2)],
      stops: colorStops(stops),
    }
  }

  // A radial gradient has its center, an offset the stand-in ignores, its
  // radii, then the stops.
  const radial =
    /^gradient\(\s*radial,\s*(\S+)\s+(\S+),\s*\S+\s+\S+,\s*(\S+)\s+(\S+),\s*(.*)\)$/s.exec(
      value.trim(),
    )
  if (!radial) return null
  const [, x, y, rx, ry, stops = ''] = radial
  return {
    kind: 'radial',
    center: `${x} ${y}`,
    radii: `${rx} ${ry}`,
    stops: colorStops(stops),
  }
}

/** colorStops reads Panorama's from, color-stop and to stops, in order. */
function colorStops(stops: string): Stop[] {
  const read = [
    ...stops.matchAll(
      /(from|to|color-stop)\(\s*(?:([\d.]+)\s*,\s*)?((?:[^()]|\([^)]*\))+)\)/g,
    ),
  ].map(([, kind, at, color = '']): Stop => ({
    at: kind === 'from' ? 0 : kind === 'to' ? 1 : Number(at),
    color: parseColor(color) ?? [0, 0, 0, 0],
  }))
  read.sort((a, b) => a.at - b.at)
  return read
}

/**
 * average returns the color a gradient shows on the whole, for what is drawn
 * over it.
 */
export function average({ stops }: Gradient): Color {
  // Weigh each color by its opacity.
  const total = stops.reduce((sum, { color }) => sum + color[3], 0)
  if (!total) return [0, 0, 0, 0]
  const part = (i: 0 | 1 | 2) =>
    toEncoded(
      stops.reduce((sum, { color }) => sum + toLinear(color[i]) * color[3], 0) /
        total,
    )
  return [part(0), part(1), part(2), total / stops.length]
}

/** gradientImage writes a gradient over backdrop as a CSS image. */
export function gradientImage(gradient: Gradient, backdrop: Color): string {
  // A browser blends opaque stops in linear light itself. It draws a
  // translucent one as it blends any color, so each step is matched.
  const opaque = gradient.stops.every(({ color }) => color[3] === 1)
  const stops = opaque
    ? gradient.stops
    : between(gradient.stops).map(({ at, color }) => ({
        at,
        color: matched(color, backdrop),
      }))
  const space = opaque && gradient.stops.length <= 2 ? ' in srgb-linear' : ''
  const list = (place: (at: number) => number) =>
    stops
      .map(({ at, color }) => `${formatColor(color)} ${+place(at).toFixed(3)}%`)
      .join(', ')
  if (gradient.kind === 'radial') {
    return `radial-gradient(ellipse ${gradient.radii} at ${gradient.center}${space}, ${list((at) => at * 100)})`
  }

  // A gradient along one axis runs between its two points.
  const { from, to } = gradient
  const axis = from[0] === to[0] ? 1 : from[1] === to[1] ? 0 : null
  if (axis !== null) {
    const [start, end] = [from[axis], to[axis]]
    const back = end < start
    const angle = axis ? (back ? 0 : 180) : back ? 270 : 90
    const place = (at: number) => {
      const along = start + (end - start) * at
      return back ? 100 - along : along
    }
    return `linear-gradient(${angle}deg${space}, ${list(place)})`
  }

  // CSS cannot name the points of a slanted one, whose angle depends on the
  // panel's shape, so a vector image the size of the panel draws it.
  const marks = (opaque ? between(stops) : stops)
    .map(
      ({ at, color: [r, g, b, a] }) =>
        `<stop offset="${+at.toFixed(4)}" stop-color="${formatColor([r, g, b, 1])}" stop-opacity="${+a.toFixed(4)}"/>`,
    )
    .join('')
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="100%" height="100%"><linearGradient id="g" gradientUnits="userSpaceOnUse" x1="${from[0]}%" y1="${from[1]}%" x2="${to[0]}%" y2="${to[1]}%">${marks}</linearGradient><rect width="100%" height="100%" fill="url(#g)"/></svg>`
  return `url("data:image/svg+xml,${encodeURIComponent(svg)}")`
}

/** between adds the colors the game shows between each two stops. */
function between(stops: readonly Stop[]): Stop[] {
  const opaque = stops.every(({ color }) => color[3] === 1)
  const blend = opaque && stops.length > 2 ? mixEncoded : mix
  return stops.flatMap((stop, i) => {
    const next = stops[i + 1]
    if (!next) return [stop]
    return Array.from({ length: steps }, (_, step) => ({
      at: stop.at + ((next.at - stop.at) * step) / steps,
      color: blend(stop.color, next.color, step / steps),
    }))
  })
}
