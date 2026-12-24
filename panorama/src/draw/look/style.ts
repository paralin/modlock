// A node's look is its style and the layers that animate over it: its hover's,
// the ones it enters from and exits to, and its cycle's far end. A layer lifts
// again without a new panel, so it holds only what the panel can return from.

import {
  type Curve,
  Easing,
  type Flow,
  Kind,
  type Node,
  type Region,
  type Style,
  type Transition,
} from '../../../../src/wasm/ui/ui.pb.js'
import { rangeLook } from '../input/range.js'
import { clamp } from '../number.js'
import { rest, styleOf } from './css.js'
import type { PanelSpec } from './spec.js'
import {
  buttonRest,
  documentInputLook,
  documentOutputLook,
  entryDisabled,
  entryLook,
} from './stock.js'

/**
 * Cycling is a cycle as the drawing runs it: key names the cycle the node
 * holds, style is its far end, seconds each way and count the swings there
 * and back, or zero to repeat.
 */
export interface Cycling {
  key: string
  style: Record<string, string>
  seconds: number
  count: number
}

/**
 * NodeLook holds a node's resolved base style, its interactive and lifecycle
 * overlay layers, its active cycle, and how long its exit transition runs.
 */
export interface NodeLook {
  style: Record<string, string>
  hover: Record<string, string>
  enter: Record<string, string>
  exit: Record<string, string>
  cycle: Cycling | null
  exitSeconds: number
}

/**
 * lookOf returns the style of a node whose stock panel is spec, and the layers
 * that animate over it. A root fills the screen, or region if it has one.
 */
export function lookOf(
  kind: Kind,
  node: Node,
  spec: PanelSpec,
  region: Region | undefined,
  parentFlow: Flow | undefined,
): NodeLook {
  // Lay the node's own style over its control's, and its region over both.
  const style: Record<string, string> = {
    ...(spec.type === 'Button' ? buttonRest : {}),
    ...(spec.control === 'textEntry' ? entryLook : {}),
    ...(spec.control === 'range' ? rangeLook : {}),
    ...(kind === Kind.DOCUMENT_INPUT ? documentInputLook : {}),
    ...(kind === Kind.DOCUMENT_OUTPUT ? documentOutputLook : {}),
    ...(spec.control === 'textEntry' && node.disabled ? entryDisabled : {}),
    ...styleOf(node.style, !node.id, parentFlow),
    ...(region ? placed(region) : {}),
  }

  // Compute the overlay layers, the cycle and the transition covering them all.
  const hover = layerOf(node.hover, style, parentFlow)
  const enter = layerOf(node.enter, style, parentFlow)
  const exit = layerOf(node.exit, style, parentFlow)
  const cycle = cyclingOf(node, style, parentFlow)
  const transition = node.style?.transition ?? cycleTransition(cycle)
  Object.assign(
    style,
    transitionOf(transition, style, {
      ...hover,
      ...enter,
      ...exit,
      ...cycle?.style,
    }),
  )
  const exitSeconds = transition?.seconds
    ? clamp(transition.seconds + (transition.delay ?? 0), 0, 120)
    : 0
  return { style, hover, enter, exit, cycle, exitSeconds }
}

/** placed returns the style properties that fill region, in screen percents. */
function placed(region: Region): Record<string, string> {
  const percent = (value: number | undefined) =>
    `${clamp((value ?? 0) * 100, 0, 100)}%`
  return {
    x: percent(region.left),
    y: percent(region.top),
    width: percent(region.width),
    height: percent(region.height),
  }
}

/**
 * layerOf returns the properties of a style laid over style, such as the
 * hover's: those that differ from style and that style either sets or can
 * return from, since the layer lifts again without a new panel.
 */
export function layerOf(
  layer: Style | undefined,
  style: Record<string, string>,
  parentFlow: Flow | undefined,
): Record<string, string> {
  if (!layer) {
    return {}
  }
  return Object.fromEntries(
    Object.entries(styleOf(layer, false, parentFlow)).filter(
      ([name, value]) =>
        style[name] !== value && (name in style || name in rest),
    ),
  )
}

/**
 * cyclingOf returns the cycle a node runs, with its far end laid over style,
 * or null for none. A cycle swings at most twenty times a second.
 */
function cyclingOf(
  node: Node,
  style: Record<string, string>,
  parentFlow: Flow | undefined,
): Cycling | null {
  const cycle = node.cycle
  const far = layerOf(cycle?.style, style, parentFlow)
  if (!cycle || Object.keys(far).length === 0) {
    return null
  }
  return {
    key: JSON.stringify(cycle),
    style: far,
    seconds: clamp(cycle.seconds ?? 0, 0.05, 60),
    count: Math.trunc(clamp(cycle.count ?? 0, 0, 1000)),
  }
}

/** cycleTransition eases a cycle each way when its node sets no transition. */
function cycleTransition(cycle: Cycling | null): Transition | undefined {
  return cycle
    ? { seconds: cycle.seconds, easing: Easing.EASE_IN_OUT }
    : undefined
}

/**
 * transitionOf returns the properties that animate the changes between style
 * and the layers over it: every property any of them writes that the game
 * animates.
 */
function transitionOf(
  transition: Transition | undefined,
  style: Record<string, string>,
  layers: Record<string, string>,
): Record<string, string> {
  // An element without a duration does not animate.
  if (!transition?.seconds) {
    return {}
  }

  // Animate each property style or a layer writes that the game can animate.
  const names = [...new Set([...Object.keys(style), ...Object.keys(layers)])]
    .filter((name) => animated.has(name))
    .map((name) => name.replace(/[A-Z]/g, (cap) => `-${cap.toLowerCase()}`))
  if (names.length === 0) {
    return {}
  }
  return {
    transitionProperty: names.join(', '),
    transitionDuration: `${clamp(transition.seconds, 0, 60)}s`,
    transitionDelay: `${clamp(transition.delay ?? 0, 0, 60)}s`,
    transitionTimingFunction: transition.curve
      ? curveOf(transition.curve)
      : easings[transition.easing ?? Easing.EASE_OUT],
  }
}

/**
 * curveOf writes a cubic Bezier timing function. Its control points' times
 * stay within the transition, as the game requires; their progress may
 * overshoot it, to spring past the end and settle back.
 */
function curveOf(curve: Curve): string {
  const time = (value: number | undefined) => clamp(value ?? 0, 0, 1)
  const progress = (value: number | undefined) => clamp(value ?? 0, -10, 10)
  return `cubic-bezier( ${time(curve.x1)}, ${progress(curve.y1)}, ${time(curve.x2)}, ${progress(curve.y2)} )`
}

/** animated holds the style properties the game animates in a transition. */
const animated = new Set([
  'width',
  'height',
  'x',
  'y',
  'margin',
  'padding',
  'backgroundColor',
  'boxShadow',
  'color',
  'fontSize',
  'borderRadius',
  'opacity',
  'letterSpacing',
  'textShadow',
  'border',
  'washColor',
  'saturation',
  'brightness',
  'contrast',
  'blur',
  'transform',
  'transformOrigin',
  'preTransformRotate2d',
])

/** easings maps each easing to the game's timing function. */
const easings: Record<Easing, string> = {
  [Easing.EASE_OUT]: 'ease-out',
  [Easing.EASE_IN]: 'ease-in',
  [Easing.EASE_IN_OUT]: 'ease-in-out',
  [Easing.LINEAR]: 'linear',
}
