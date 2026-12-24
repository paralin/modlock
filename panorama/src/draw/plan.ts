// A plan is what a node asks of its panel, and decides whether the panel it was
// drawn in before still serves.

import { type Flow, Kind, type Region } from '../../../src/wasm/ui/ui.pb.js'
import type { Drawn } from './drawn.js'
import type { Sheet } from './layout/loader.js'
import type { Surface } from './menu.js'
import type { Panel } from './panel.js'
import { rest } from './look/css.js'
import type { PanelSpec } from './look/spec.js'
import type { NodeLook } from './look/style.js'

/**
 * Place is where a node hangs: its parent's panel, how that lays it out, the
 * box a root fills instead of the screen, and the menu the node opens with.
 */
export interface Place {
  readonly parent: Panel
  readonly flow?: Flow
  readonly region?: Region
  readonly menu?: Surface
}

/** Plan is what a node asks of its panel, resolved before one is kept or made. */
export interface Plan {
  readonly id: string
  readonly kind: Kind
  /** layout is the URL of a layout node's layout, or null without one. */
  readonly layout: string | null
  /** sheets are the style sheets a root loads. */
  readonly sheets: readonly Sheet[]
  readonly spec: PanelSpec
  readonly look: NodeLook
  /** timed is the look the mod's timelines give the node now. */
  readonly timed: TimedLook
}

/** TimedLook is a look timelines lay over a node: style properties and classes. */
export interface TimedLook {
  readonly style: Record<string, string>
  readonly classes: string[]
}

/**
 * keeps reports whether a node's last panel can show what the node asks for
 * now: its type, parent, creation properties, layout and sheets stay, and each
 * property it holds that the new look drops has a resting value to return to.
 */
export function keeps(old: Drawn, plan: Plan, parent: Panel): boolean {
  const { spec, look, timed } = plan
  const target = {
    ...look.style,
    ...(old.over ? look.hover : {}),
    ...timed.style,
    ...old.phase,
  }
  return (
    !old.unloading &&
    old.parent === parent &&
    old.made === spec.made &&
    old.layout === plan.layout &&
    old.sheets === JSON.stringify(plan.sheets) &&
    Object.keys(old.written).every((name) => name in target || name in rest) &&
    old.panel.IsValid() &&
    old.panel.paneltype === spec.type
  )
}

/**
 * takesPointer reports whether a node's panel takes the pointer: to be
 * pressed, to answer hover, or to scroll.
 */
export function takesPointer(kind: Kind, drawn: Drawn): boolean {
  return (
    kind === Kind.BUTTON ||
    kind === Kind.MENU_CLOSE ||
    kind === Kind.DOCUMENT_OUTPUT ||
    kind === Kind.INPUT ||
    Object.keys(drawn.hover).length !== 0 ||
    !!drawn.tooltip ||
    !!drawn.item ||
    !!drawn.ability ||
    !!drawn.hoverSound ||
    /scroll/.test(drawn.style.overflow ?? '')
  )
}
