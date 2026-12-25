// What a mod builds its interface from: the elements JSX may use and the props
// each takes.

import type {
  ActionPhase,
  DocumentFailure,
  Player,
  Wheel,
} from '../host.gen.js'
import type { Style } from './style-types.js'

/**
 * Clock counts a label's time in the player's game, so the mod draws it once
 * and not every second. It starts at seconds as the player first sees it and
 * counts down to zero, or up when up is set, unless paused. Format writes
 * 'minutes' as "4:05", 'seconds' as "245" or 'tenths' as "9.4". A change to
 * any of its fields starts the count again from seconds; change run to
 * restart the same clock, such as at each round.
 */
export interface Clock {
  seconds: number
  up?: boolean
  paused?: boolean
  format?: 'minutes' | 'seconds' | 'tenths'
  run?: number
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

/** MenuProps describes a surface whose visibility and focus stay local. */
export interface MenuProps extends PanelProps {
  mode?: 'manual' | 'hold' | 'toggle'
  openLabel?: string
  openRequest?: number
  priority?: number
}

/**
 * DocumentInputProps describes a blank draft submitted only with its button.
 * onSubmit receives each document that arrives whole, and onFailure each
 * submission that ended without one, so the mod can tell the player. A
 * failure is undefined when a newer host gives a reason this library does not
 * name.
 */
export interface DocumentInputProps extends ElementProps {
  placeholder?: string
  submitLabel?: string
  disabled?: boolean
  onSubmit: (player: Player, text: string) => void
  onFailure?: (player: Player, failure?: DocumentFailure) => void
}

/** DocumentOutputProps shows up to 262,144 UTF-8 bytes the player can select. */
export interface DocumentOutputProps extends ElementProps {
  text: string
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
 * Props are an element's props: every intrinsic element's, by name, so the
 * encoder reads them as typed fields. A component's props pass through to it.
 */
export interface Props {
  readonly class?: string
  readonly style?: Style
  readonly hover?: Style
  readonly tooltip?: string
  readonly item?: string
  readonly ability?: AbilityTip
  readonly hoverSound?: string
  readonly measure?: string
  readonly children?: Child
  readonly src?: string
  readonly scaling?: Scaling
  readonly hero?: number
  readonly look?: HeroLookName
  readonly data?: unknown
  readonly sound?: string
  readonly disabled?: boolean
  readonly focusOrder?: number
  readonly initialFocus?: boolean
  readonly submits?: boolean
  readonly onPress?: (player: Player) => void
  readonly onAction?: LayoutPressHandler
  readonly bindings?: Readonly<Record<string, Binding>>
  readonly enter?: Style
  readonly exit?: Style
  readonly cycle?: Cycle
  readonly hideInChat?: boolean
  readonly speaking?: Player
  readonly token?: string
  readonly variables?: Readonly<Record<string, string | number>>
  readonly clock?: Clock
  readonly steamId?: bigint
  readonly value?: string | number
  readonly placeholder?: string
  readonly maxLength?: number
  readonly min?: number
  readonly max?: number
  readonly step?: number
  readonly on?: boolean
  readonly options?: readonly string[]
  readonly selected?: number | string
  readonly focusStyle?: Style
  readonly selectedStyle?: Style
  readonly handles?: readonly RangeHandle[]
  readonly rowHeight?: number
  readonly row?: Child
  readonly rows?: readonly ListRow[]
  readonly onChange?: ChangeHandler
  readonly onHold?: (player: Player, handle: string, phase: ActionPhase) => void
  readonly onMove?: (player: Player, values: number[]) => void
  readonly onWheel?: (player: Player, wheel: Wheel) => void
  readonly mode?: 'manual' | 'hold' | 'toggle'
  readonly openLabel?: string
  readonly openRequest?: number
  readonly priority?: number
  readonly submitLabel?: string
  readonly text?: string
  readonly onSubmit?: (player: Player, text: string) => void
  readonly onFailure?: (player: Player, failure?: DocumentFailure) => void
}

/**
 * ElementProps are the props every drawn element takes. hover is the style
 * drawn over style while the pointer is over the element; tooltip is the text
 * the game's tooltip shows then, item names an item by class name, such as
 * 'upgrade_ability_power_shard', whose shop card shows instead, ability names
 * an ability whose window shows instead of either, and hoverSound is the
 * game's sound event played as the pointer enters, such as
 * 'UI.MainMenu.Hover'. An element with any of them takes the pointer, so the
 * game behind it does not.
 */
export interface ElementProps {
  /** class names the element's classes in the mod's sheets, separated by spaces. */
  class?: string
  style?: Style
  hover?: Style
  tooltip?: string
  item?: string
  ability?: AbilityTip
  hoverSound?: string
  /** measure names the element in the placement reports of followPlacement. */
  measure?: string
  /** enter is the style the element's panel starts from when it first shows. */
  enter?: Style
  /** exit is the style the element's panel eases to as it leaves. */
  exit?: Style
  /** cycle swings the element to another style and back while it shows. */
  cycle?: Cycle
  /**
   * hideInChat hides the element while the player has the game's chat box
   * open, which then shows the chat history itself.
   */
  hideInChat?: boolean
  /**
   * speaking shows the element only while the player hears this player on
   * voice chat, and for a moment after. The player's game shows and hides
   * it, so voices starting and stopping draw nothing again.
   */
  speaking?: Player
}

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
 * Cycle swings an element from its style to style and back, each way taking
 * seconds, count times or, without a count, while it shows.
 */
export interface Cycle {
  style: Style
  seconds: number
  count?: number
}

/** PanelProps lay out a panel, which groups its children. */
export interface PanelProps extends ElementProps {
  children?: Child
}

/**
 * LabelProps show text: the label's text children, joined, or the game's text
 * for token in the player's language, with each {s:name} place in it filled
 * from variables. A clock's time stands in for the text, or fills the token's
 * {s:clock} place.
 */
export interface LabelProps extends ElementProps {
  children?: Child
  token?: string
  variables?: Readonly<Record<string, string | number>>
  clock?: Clock
}

/** AvatarProps show the Steam picture of the player with steamId. */
export interface AvatarProps extends ElementProps {
  steamId: bigint
}

/**
 * InputProps are the props every input takes. A disabled input takes no
 * changes.
 */
export interface InputProps extends ElementProps, FocusProps {
  disabled?: boolean
}

/**
 * FocusProps place a button or input in the keyboard's reach: focusOrder is
 * its place in the game's keyboard and controller navigation, lowest first,
 * and initialFocus gives it the keyboard when its menu opens.
 */
export interface FocusProps {
  focusOrder?: number
  initialFocus?: boolean
}

/**
 * EntryProps make a box the player types a line into: value is its text,
 * placeholder the faint text it shows empty, and maxLength its limit in
 * characters, 100 unless set, and at most 240 bytes of text.
 */
export interface EntryProps extends InputProps {
  value?: string
  placeholder?: string
  maxLength?: number
  onChange?: (player: Player, text: string) => void
}

/**
 * SliderProps make a bar the player drags to a number from min to max, 0 to 1
 * unless set, stopping at each step when step is set.
 */
export interface SliderProps extends InputProps {
  value?: number
  min?: number
  max?: number
  step?: number
  onChange?: (player: Player, value: number) => void
  /** onWheel receives one wheel step and its pointer anchor while enabled. */
  onWheel?: (player: Player, wheel: Wheel) => void
}

/** RangeHandle is one handle of a range: its name and the value it holds. */
export interface RangeHandle {
  readonly name: string
  readonly value: number
}

/**
 * RangeProps make a track with several handles the player drags, such as a
 * minimum, a favored value and a maximum, from min to max, 0 to 1 unless set,
 * stopping at each step when step is set. The handles keep their order: one
 * stops at its neighbors. While the player holds a handle the game moves it,
 * and onChange receives every handle's value, in order, when they let go.
 * Left and right step the active handle from the keyboard or a controller,
 * confirm makes the next handle active, and each step reaches onChange at
 * once and onHold as 'released'.
 * onHold hears each hold: 'pressed' as the player takes a handle, then
 * 'released', or 'cancelled' when a stock overlay or the menu's closing ended
 * it and put the handles back.
 * onMove receives every handle's value while the player drags one, at most
 * ten times a second, so the mod can preview where the hold would land; a
 * mod that previews shows its own values again on 'cancelled'.
 */
export interface RangeProps extends InputProps {
  handles: readonly RangeHandle[]
  min?: number
  max?: number
  step?: number
  onChange?: (player: Player, values: number[]) => void
  onHold?: (player: Player, handle: string, phase: ActionPhase) => void
  onMove?: (player: Player, values: number[]) => void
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
 * ListProps make a list that scrolls its rows, drawing only those in view.
 * rowHeight is each row's height in pixels, from 1 to 1000, and row the
 * template each row is drawn from: a panel, label or image holding at most
 * fifteen more, with no buttons or inputs. A list holds at most 20,000 rows.
 * The mod keeps the rows and sends each player only the window of rows their
 * screen shows, at most 256, and 2 MiB of windows across a player's
 * interface, so showing or scrolling a list costs its window, not its rows.
 * The mod orders a rows array once and draws it again from that order, even
 * after a draw without it, so pass a new array to change rows. A WebAssembly
 * build copies an array whose rows have other properties than ListRow each
 * time the array is passed here, and orders each copy again, so give a rows
 * array the type ListRow[].
 *
 * The player focuses a row with the arrow keys or the controller, and chooses
 * it with Enter, the controller's confirm or a click, which calls onChange
 * with the row's key. The focus stays on its row as rows come and go. The
 * mod keeps the chosen row and draws it back as selected, which shows until
 * its row leaves the list. focusStyle and selectedStyle paint the focused and
 * the selected row over the row's own style.
 */
export interface ListProps extends ElementProps {
  rowHeight: number
  row: Child
  rows: readonly ListRow[]
  selected?: string
  focusStyle?: Style
  selectedStyle?: Style
  onChange?: (player: Player, key: string) => void
}

/** ToggleProps make a box the player checks, labeled by its text children. */
export interface ToggleProps extends InputProps {
  children?: Child
  on?: boolean
  onChange?: (player: Player, on: boolean) => void
}

/** DropdownProps let the player pick one of options; selected is its index. */
export interface DropdownProps extends InputProps {
  options: readonly string[]
  selected?: number
  onChange?: (player: Player, index: number) => void
}

/**
 * Scaling fits a picture into its element's box: 'fit' shows it whole, 'cover'
 * fills the box and crops, 'stretch' fills the box and stretches, 'fitWidth'
 * and 'fitHeight' fit one side, and 'none' draws it at its own size.
 */
export type Scaling =
  | 'fit'
  | 'cover'
  | 'stretch'
  | 'fitWidth'
  | 'fitHeight'
  | 'none'

/**
 * ImageProps show an image from the game's content, such as
 * 'file://{images}/hud/icon.png', or from the mod's own content with {addon}
 * in place of its addon's name, such as 'file://{images}/{addon}/mark.png'.
 */
export interface ImageProps extends ElementProps {
  src: string
  scaling?: Scaling
}

/**
 * HeroLookName is one of the game's pictures of a hero: 'small' the square
 * portrait of the kill feed, 'card' the hero picker's tall card, 'icon' the
 * round icon, 'vertical' the hero grid's narrow portrait, 'topBar' the top
 * bar's portrait and 'minimap' the minimap icon.
 */
export type HeroLookName =
  | 'small'
  | 'card'
  | 'icon'
  | 'vertical'
  | 'topBar'
  | 'minimap'

/** HeroProps show a picture of hero, by the game's hero id. */
export interface HeroProps extends ElementProps {
  hero: number
  look?: HeroLookName
  scaling?: Scaling
}

/**
 * ButtonProps make a button, which holds its children and calls onPress
 * with the player who pressed it. Players press buttons while they have a
 * cursor. sound is the game's sound event the press plays, such as
 * 'UI.MainMenu.Activate', and a disabled button takes no presses.
 */
export interface ButtonProps extends ElementProps, FocusProps {
  children?: Child
  sound?: string
  disabled?: boolean
  /** submits makes Enter in an entry of the button's menu press it. */
  submits?: boolean
  onPress?: (player: Player) => void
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

/**
 * LayoutProps load a layout from the mod's content addon: src is its path
 * there, such as 'shop.xml'. The layout keeps the fonts, art and localized
 * strings its author drew, and bindings set parts of its panels by their ids,
 * at most 64, so a layout needs no script. data is the JSON value a layout's
 * own script reads with Modlock.data, and onAction hears each press its
 * script sends with Modlock.press. A layout with bindings takes presses only
 * from the bindings with an onPress.
 */
export interface LayoutProps {
  class?: string
  style?: Style
  src: string
  data?: unknown
  bindings?: Readonly<Record<string, Binding>>
  onAction?: LayoutPressHandler
  /** measure names the layout in the placement reports of followPlacement. */
  measure?: string
}

/**
 * Binding sets parts of one panel of a layout and leaves the rest as the
 * layout's author drew it. An unset field keeps the author's value, and one
 * the mod stops setting returns to it. A panel the layout lacks leaves the
 * binding undrawn and the rest drawn.
 */
export interface Binding {
  /** text replaces a label's words. */
  text?: string
  /**
   * token replaces a label's words with the game's text for it in the
   * player's language, each {s:name} place filled from variables.
   */
  token?: string
  variables?: Readonly<Record<string, string | number>>
  /** visible shows or hides the panel. */
  visible?: boolean
  /** class adds classes from the layout's sheets, separated by spaces. */
  class?: string
  /** style sets inline style; a property it drops returns to the author's. */
  style?: Style
  /**
   * src sets an image's picture from the game's content. The game cannot
   * read a picture back, so the last one set stays until the layout loads
   * again.
   */
  src?: string
  /** onPress runs when the player presses the panel. */
  onPress?: (player: Player) => void
}

/** JSX types the elements a mod's JSX may use. */
export declare namespace JSX {
  type Element = UiElement
  // The compiler applies IntrinsicAttributes only to components, so each
  // element takes a key as well.
  interface IntrinsicElements {
    menu: MenuProps & IntrinsicAttributes
    menuClose: PanelProps & IntrinsicAttributes
    documentInput: DocumentInputProps & IntrinsicAttributes
    documentOutput: DocumentOutputProps & IntrinsicAttributes
    panel: PanelProps & IntrinsicAttributes
    label: LabelProps & IntrinsicAttributes
    image: ImageProps & IntrinsicAttributes
    hero: HeroProps & IntrinsicAttributes
    button: ButtonProps & IntrinsicAttributes
    layout: LayoutProps & IntrinsicAttributes
    avatar: AvatarProps & IntrinsicAttributes
    entry: EntryProps & IntrinsicAttributes
    slider: SliderProps & IntrinsicAttributes
    toggle: ToggleProps & IntrinsicAttributes
    dropdown: DropdownProps & IntrinsicAttributes
    range: RangeProps & IntrinsicAttributes
    list: ListProps & IntrinsicAttributes
  }
  interface IntrinsicAttributes {
    key?: string | number
  }
  interface ElementChildrenAttribute {
    children: unknown
  }
}
