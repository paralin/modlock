import type { ActionPhase, Bounds, Overlay, Player } from '../host.gen.js'
import type {
  ElementProps,
  EntryProps,
  Props,
  TimelineStep,
} from './types.gen.js'

// The parts of the interface's public types that the schema cannot say: what a
// tree is made of, the values a mod writes in another shape than the wire's,
// and the handlers of the calls that follow a player's game.

/**
 * Length is a size: pixels, a percentage of the parent, 'fit' to size to the
 * children, or 'fill' to share the space left in the parent's flow.
 */
export type Length = number | `${number}%` | 'fit' | 'fill'

/**
 * Edges are distances in pixels: one for every side, [vertical, horizontal],
 * or [top, right, bottom, left]. They are an array rather than a union of
 * tuples, which scriptc does not compile.
 */
export type Edges = number | readonly number[]

/**
 * Gradient blends colors across an element in place of its background. The
 * colors run down by default; at places each color from 0 to 1, spaced evenly
 * when unset.
 */
export interface Gradient {
  shape?: 'down' | 'right' | 'up' | 'left' | 'radial'
  colors: readonly string[]
  at?: readonly number[]
}

/**
 * Clip draws only part of an element and its children. Rect is a box,
 * [top, right, bottom, left], each side a percent of the element's size from
 * its top or left edge, so [0, 50, 100, 0] is its left half. Without rect, the
 * clip is a slice of a circle about center, [x, y] percents of the element's
 * size and its middle unless set, through sweep degrees from start, as the
 * game draws a cooldown ring. A transition does not ease a clip; draw it
 * again to fill a ring over time.
 */
export interface Clip {
  rect?: readonly number[]
  center?: readonly number[]
  start?: number
  sweep?: number
}

/** Child is anything an element may hold. Text becomes a label. */
export type Child =
  | UiElement
  | string
  | number
  | boolean
  | null
  | undefined
  | readonly Child[]

/** Component returns the elements that stand for its props. */
export type Component<P> = (props: P) => Child

/**
 * UiElement is one element of an interface, as JSX builds it. A component's
 * element is a fragment holding what the component returned.
 */
export interface UiElement {
  readonly type: string
  readonly props: Props
  readonly key?: string
}

/**
 * ChangeHandler is the handler of any input: it takes the value the control
 * holds, whose type each element's props narrow. The method form makes the
 * parameter bivariant, so a handler of a text, a number or a flag fits, and
 * the host checks the value against the handler's own type when it calls; a
 * parameter of type never would refuse every value in a scriptc build.
 */
export type ChangeHandler = {
  bivarianceHack(player: Player, value: unknown): void
}['bivarianceHack']

/**
 * AbilityTip is the game's own window for an ability, in the player's
 * language: name is the ability's class name, such as 'ability_bebop_hook',
 * and player is whose hero the window reads its numbers from, a hero that
 * stands on the map, such as a bot that plays it.
 */
export interface AbilityTip {
  readonly name: string
  readonly player: Player
}

/**
 * ListRow is one row of a list: its key, 1 to 64 bytes and distinct within
 * the list, the rank and sort text that order the rows, least rank first, and
 * the fields its template's "{field}" names show, at most sixteen, each named
 * by letters, digits and '_'.
 */
export interface ListRow {
  readonly key: string
  readonly rank?: number
  readonly sort?: string
  readonly fields?: Readonly<Record<string, string>>
}

/**
 * LayoutPressHandler hears a press a layout's script sent: the player the
 * server says sent it, its action and its JSON payload, undefined for none.
 */
export type LayoutPressHandler = (
  player: Player,
  action: string,
  payload: unknown,
) => void

/** AbilityBarHandler takes a click on the ability in slot, 0 to 3. */
export type AbilityBarHandler = (player: Player, slot: number) => void

/** ActionHandler takes one phase of a game action player used. */
export type ActionHandler = (player: Player, phase: ActionPhase) => void

/** OverlayHandler takes the stock overlay that now holds player's input. */
export type OverlayHandler = (player: Player, overlay: Overlay) => void

/**
 * Placement is where a player's screen places the interface, in layout
 * units from the screen's top left, where the screen is 1080 units tall:
 * the screen's size, the HUD's frame, and the box of each element whose
 * measure names it.
 */
export interface Placement {
  /** screen is the whole screen, at 0, 0. */
  readonly screen: Bounds
  /** hud is the HUD's frame, the middle 16:9 of a wider screen that keeps it there. */
  readonly hud: Bounds
  /** measured holds the box of each measured element, by its name. */
  readonly measured: ReadonlyMap<string, Bounds>
}

/** PlacementHandler takes where player's screen places the interface. */
export type PlacementHandler = (player: Player, placement: Placement) => void

/** ShownAbility is the ability abilityDisplay shows in one slot. */
export interface ShownAbility {
  /** name is the ability's class name, whose window the game shows over it. */
  readonly name: string
  /** image is its picture, a path in the game's content as an image's src. */
  readonly image: string
  /** upgrades holds its bought tiers as Ability.upgrades: bit 0 unlocks it. */
  readonly upgrades?: number
}

/** AbilityRow is the four abilities, in slot order, shown for one player. */
export interface AbilityRow {
  readonly player: Player
  /** abilities holds slots 0 to 3; an undefined slot shows the game's own. */
  readonly abilities: readonly (ShownAbility | undefined)[]
}

/**
 * Timeline is a timed presentation: its steps run on the player's own time,
 * or, with clock 'game', hold while the game is paused.
 */
export interface Timeline {
  readonly clock?: 'wall' | 'game'
  readonly steps: readonly TimelineStep[]
}

/**
 * FocusProps place a button or input in the keyboard's reach: focusOrder is
 * its place in the game's keyboard and controller navigation, lowest first,
 * and initialFocus gives it the keyboard when its menu opens.
 */
export type FocusProps = Pick<EntryProps, 'focusOrder' | 'initialFocus'>

/**
 * InputProps are the props every input takes. A disabled input takes no
 * changes.
 */
export interface InputProps extends ElementProps, FocusProps {
  disabled?: boolean
}
