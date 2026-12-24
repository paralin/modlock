// Drawn is what the drawing keeps of each node between draws, which the
// drawing's parts read and write.

import type { Flow, Slider } from '../../../src/wasm/ui/ui.pb.js'
import type { Ticking } from './clock.js'
import type { Form } from './input/document.js'
import type { RangeControl } from './input/range.js'
import type { LayoutBindings } from './layout/binding.js'
import type { Surface } from './menu.js'
import type { Panel } from './panel.js'
import type { Control } from './look/spec.js'
import type { Cycling } from './look/style.js'

/**
 * Tip is what a node's panel shows under the pointer: nothing, its text, its
 * item's shop card or its ability's window.
 */
type Tip = '' | 'text' | 'item' | 'ability'

/**
 * Drawn is one node's panel, its parent, the properties it was made with as
 * JSON, and its style: the node's own, its hover's, the phase over both, its
 * exit style and how long it eases out, and what the panel holds now. It
 * keeps the node's pointer feedback for the panel's events, and which of its
 * tooltip and its item's shop card shows. An input records its control and the
 * mod's value as last drawn. A layout node's panel also records the layout's
 * URL, whether it loaded, whether it was told it is leaving, and the data set
 * on it. A root records its sheets' layout URLs and the panels nested for the
 * sheets after the first, and every panel its classes.
 */
export interface Drawn {
  menu?: Surface
  form?: Form
  panel: Panel
  parent: Panel
  made: string
  style: Record<string, string>
  hover: Record<string, string>
  phase: Record<string, string>
  exit: Record<string, string>
  exitSeconds: number
  cycle: Cycling | null
  written: Record<string, string>
  control: Control | null
  slider: Slider | undefined
  /** range draws a range input and drives the player's hold on it. */
  range: RangeControl | null
  value: string
  over: boolean
  focused: boolean
  tooltip: string
  item: number
  ability: number
  abilityPlayer: number
  tipped: Tip
  sound: string
  hoverSound: string
  disabled: boolean
  layout: string | null
  loaded: boolean
  /** bindings binds the named panels of a loaded layout, else null. */
  bindings: LayoutBindings | null
  unloading: boolean
  data: string
  sheets: string
  nested: Panel[]
  classes: string[]
  /** parentFlow is how the node's parent lays it out. */
  parentFlow: Flow | undefined
  /** timed and timedClasses are the look the mod's timelines give the node. */
  timed: Record<string, string>
  timedClasses: string[]
  clock: Ticking | null
  hideInChat: boolean
  /** speaking is the player name whose voice shows the node, or ''. */
  speaking: string
  /** submits marks the button Enter in an entry of its menu presses. */
  submits: boolean
  /** measure is the name the node's bounds are reported by, or ''. */
  measure: string
}
