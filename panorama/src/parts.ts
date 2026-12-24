// describe turns one node of a mod's tree into a Part: the stock panel that
// draws it, what the panel is made with, its styles and what its events mean.
// It is a pure function, so a node draws alike on every host. The panels the
// renderer adds of its own, such as a range's knobs, are parts too.

import {
  Easing,
  HeroLook,
  Kind,
  type Node,
  type Range,
  type Region,
  Scaling,
  type Slider,
  type Style,
} from '../../src/wasm/ui/ui.pb.js'
import { isClassName } from './gen/names.js'
import type { Cycle, Layers } from './motion.js'
import {
  clamp,
  finite,
  overlayOf,
  type Place,
  type Styles,
  styleOf,
  transitionOf,
} from './props.js'
import { type Track, trackRange } from './range.js'

/** Act is what an event on a part's panel means to the drawing. */
export type Act =
  | { act: 'press' }
  | { act: 'point'; over: boolean }
  | { act: 'edit' }
  | { act: 'submit' }
  | { act: 'focus'; on: boolean }
  | { act: 'wheel'; steps: number }
  | { act: 'openMenu' }
  | { act: 'cancelMenu' }
  | { act: 'scrollList'; steps: number }
  | { act: 'moveRow'; rows: number }
  | { act: 'chooseRow' }
  | { act: 'pressRow'; list: string }
  | { act: 'stepHandle'; steps: number }
  | { act: 'nextHandle' }
  | { act: 'grabHandle'; handle: number }
  | { act: 'dropHandle' }
  | { act: 'sendDocument' }

/** nativeEvents are the events a panel takes through RegisterEventHandler. */
export const nativeEvents = [
  'ScrollUp',
  'ScrollDown',
  'DragStart',
  'DragEnd',
] as const

/** PanelEvent is an event a part can listen to. */
export type PanelEvent =
  | (typeof nativeEvents)[number]
  | 'onactivate'
  | 'onmouseover'
  | 'onmouseout'
  | 'onfocus'
  | 'onblur'
  | 'oncancel'
  | 'oninputsubmit'
  | 'ontextentrychange'
  | 'onvaluechanged'
  | 'onmoveup'
  | 'onmovedown'
  | 'onmoveleft'
  | 'onmoveright'

/** Content is what fills a part's panel, apart from its children. */
export type Content =
  | { case: 'none' }
  /** text is the renderer's own words, or a document's. */
  | { case: 'text'; text: string }
  /** label is the node's text, token and clock, in the player's language. */
  | { case: 'label' }
  | { case: 'image'; path: string }
  /** layout and sheet are files of the mod's addon; url is null for none. */
  | { case: 'layout'; path: string; url: string | null; data: string }
  | { case: 'sheet'; path: string; url: string }
  /** input is a control that shows the mod's value and takes the player's. */
  | { case: 'input' }
  /** option is one of its parent dropdown's options. */
  | { case: 'option' }

/** Part is one panel as it should be drawn. */
export interface Part {
  /** key names the part within its mod: the node's id, or id~name for ours. */
  readonly key: string
  /** name is the panel's id, which a mod's style sheets can select. */
  readonly name: string
  readonly type: string
  /** made is what the game reads only as it creates the panel. */
  readonly made?: Record<string, string>
  /** identity changes when the part needs a new panel. */
  readonly identity: string
  readonly layers: Layers
  readonly classes: readonly string[]
  readonly content: Content
  /** hittest, enabled and visible are left as the game has them when unset. */
  readonly hittest?: boolean
  readonly enabled?: boolean
  readonly visible?: boolean
  /** takesFocus makes the panel a stop in the keyboard's navigation. */
  readonly takesFocus?: boolean
  readonly on: Partial<Record<PanelEvent, Act>>
}

/** Links resolves the files a node names in its mod's content addon. */
export interface Links {
  /** layout returns a layout's URL, or null when the host does not load it. */
  layout(path: string): string | null
  /** image returns an image's path as the game loads it, or '' for none. */
  image(path: string): string
  /** sheets returns each loadable style sheet's path and layout URL. */
  sheets(paths: readonly string[]): [string, string][]
}

/** Spot is where describe finds a node: its place, and its role in a list. */
export interface Spot extends Place {
  /** region is the part of the screen a root fills, if not all of it. */
  readonly region?: Region
  /** scrolls is true for a list's own panel. */
  readonly scrolls?: boolean
  /** rowOf is the id of the list this node is a row of. */
  readonly rowOf?: string
}

/** panelTypes maps each kind of node to the stock panel that draws it. */
const panelTypes: Record<Kind, string> = {
  [Kind.PANEL]: 'Panel',
  [Kind.LABEL]: 'Label',
  [Kind.IMAGE]: 'Image',
  [Kind.BUTTON]: 'Button',
  [Kind.LAYOUT]: 'Panel',
  [Kind.ROUTE]: 'Panel',
  [Kind.HERO_IMAGE]: 'CitadelHeroImage',
  [Kind.INPUT]: 'Panel',
  [Kind.AVATAR]: 'CitadelAvatarImage',
  [Kind.MENU]: 'Panel',
  [Kind.MENU_CLOSE]: 'Button',
  [Kind.DOCUMENT_INPUT]: 'Panel',
  [Kind.DOCUMENT_OUTPUT]: 'Label',
  [Kind.LIST]: 'Panel',
}

/** Control is the control an input draws, as its node names it. */
export type Control = NonNullable<NonNullable<Node['input']>['case']>

/** controls maps each input's control to its stock panel and its events. */
const controls: Record<Control, { type: string; on: Part['on'] }> = {
  textEntry: {
    type: 'TextEntry',
    on: {
      ontextentrychange: { act: 'edit' },
      oninputsubmit: { act: 'submit' },
      onfocus: { act: 'focus', on: true },
      onblur: { act: 'focus', on: false },
    },
  },
  slider: {
    type: 'Slider',
    on: {
      onvaluechanged: { act: 'edit' },
      ScrollUp: { act: 'wheel', steps: 1 },
      ScrollDown: { act: 'wheel', steps: -1 },
    },
  },
  toggle: { type: 'ToggleButton', on: { onactivate: { act: 'edit' } } },
  dropdown: { type: 'DropDown', on: { oninputsubmit: { act: 'edit' } } },
  range: {
    type: 'Panel',
    on: {
      onmoveleft: { act: 'stepHandle', steps: -1 },
      onmoveright: { act: 'stepHandle', steps: 1 },
      onactivate: { act: 'nextHandle' },
      onfocus: { act: 'focus', on: true },
      onblur: { act: 'focus', on: false },
    },
  },
}

/** listEvents scroll a list and step the row it focuses. */
const listEvents: Part['on'] = {
  ScrollUp: { act: 'scrollList', steps: -1 },
  ScrollDown: { act: 'scrollList', steps: 1 },
  onmoveup: { act: 'moveRow', rows: -1 },
  onmovedown: { act: 'moveRow', rows: 1 },
  onactivate: { act: 'chooseRow' },
}

/** hoverEvents follow the pointer onto and off a panel. */
const hoverEvents: Part['on'] = {
  onmouseover: { act: 'point', over: true },
  onmouseout: { act: 'point', over: false },
}

/**
 * buttonRest is what every Button panel starts from. The game's HUD sheet
 * fills a stock Button with grey and draws a 4px border around it while the
 * pointer is over it, which grows it and pushes its neighbors aside. An inline
 * value outranks the sheet, so a button rests like a plain panel, and its own
 * fill and border are written over this.
 */
const buttonRest: Styles = { backgroundColor: 'none', border: '0px none' }

/**
 * entryLook is the game's own text box, which a text entry wears under its
 * mod's style. The stock styles that draw the box, and hide the placeholder
 * under typed text, reach no panel the drawing makes, so a bare entry would
 * show only small unboxed text.
 */
export const entryLook = {
  width: '352px',
  height: '44px',
  padding: '8px 12px 8px 12px',
  backgroundColor: 'rgba(26, 26, 26, 0.900)',
  border: '2px solid rgba(198, 198, 198, 0.200)',
  borderRadius: '4px',
  color: 'rgba(255, 239, 215, 1.000)',
  fontSize: '18px',
  fontWeight: 'semi-bold',
  whiteSpace: 'nowrap',
  textOverflow: 'clip',
}

/** entryFocused brightens a text entry's border while it holds the keyboard. */
const entryFocused: Styles = { border: '2px solid rgba(255, 239, 215, 0.700)' }

/** entryDisabled dims a text entry that takes no edits. */
const entryDisabled: Styles = {
  backgroundColor: 'rgba(26, 26, 26, 0.500)',
  color: 'rgba(255, 239, 215, 0.500)',
}

/** rangeLook is a range's size when its mod sets none. */
const rangeLook: Styles = { width: '320px', height: '32px', overflow: 'noclip' }

/** scalings maps each way to fit a picture to the game's scaling value. */
const scalings: Partial<Record<Scaling, string>> = {
  [Scaling.FIT]: 'stretch-to-fit-preserve-aspect',
  [Scaling.COVER]: 'stretch-to-cover-preserve-aspect',
  [Scaling.STRETCH]: 'stretch',
  [Scaling.FIT_WIDTH]: 'stretch-to-fit-x-preserve-aspect',
  [Scaling.FIT_HEIGHT]: 'stretch-to-fit-y-preserve-aspect',
  [Scaling.NONE]: 'none',
}

/** looks maps each picture of a hero to the game's hero image style. */
const looks: Record<HeroLook, string> = {
  [HeroLook.SMALL]: 'small',
  [HeroLook.CARD]: 'hero_card',
  [HeroLook.ICON]: 'icon',
  [HeroLook.VERTICAL]: 'vertical',
  [HeroLook.TOP_BAR]: 'top_bar',
  [HeroLook.MINIMAP]: 'minimap_icon',
}

/** describe returns the part that draws node, whose id is id, at spot. */
export function describe(
  mod: string,
  id: string,
  node: Node,
  spot: Spot,
  links: Links,
): Part {
  // Resolve the panel, its files, and what the game reads only at creation.
  const kind = id === '' ? Kind.PANEL : (node.kind ?? Kind.PANEL)
  const input = kind === Kind.INPUT ? node.input : undefined
  const control = input?.case ? controls[input.case] : undefined
  const type = control?.type ?? panelTypes[kind] ?? 'Panel'
  const made = madeWith(kind, node)
  const sheets = id === '' ? links.sheets(node.sheets ?? []) : []
  const content = contentOf(kind, node, sheets, links)
  const layers = layersOf(kind, node, type, spot)

  // A panel takes the pointer to be pressed, to answer hover, or to scroll. A
  // layout's own root decides that for itself.
  const pressed =
    kind === Kind.BUTTON || kind === Kind.MENU_CLOSE || kind === Kind.INPUT
  const layout = content.case === 'layout'
  const hittest =
    pressed ||
    kind === Kind.DOCUMENT_OUTPUT ||
    !!spot.scrolls ||
    spot.rowOf !== undefined ||
    Object.keys(layers.hover ?? {}).length !== 0 ||
    !!(node.tooltip || node.item || node.ability || node.hoverSound) ||
    /scroll/.test(layers.own.overflow ?? '')
  return {
    key: id,
    name: id === '' ? `ModlockUi_${mod.replace(/\W/g, '_')}` : 'ModlockUiNode',
    type,
    made,
    identity: JSON.stringify([
      kind,
      made,
      node.documentInput?.placeholder,
      input?.case === 'dropdown' ? input.value.options : null,
      input?.case === 'range' ? handleNames(input.value) : null,
      layout ? content.url : null,
      sheets,
    ]),
    layers,
    classes: [...new Set(node.classes ?? [])].filter(isClassName),
    content,
    hittest: layout && content.url ? undefined : hittest,
    enabled:
      kind === Kind.BUTTON || kind === Kind.INPUT ? !node.disabled : undefined,
    takesFocus: spot.scrolls || input?.case === 'range',
    on: {
      ...(layout && content.url ? {} : hoverEvents),
      ...(kind === Kind.BUTTON ? { onactivate: { act: 'press' } } : {}),
      ...(kind === Kind.MENU_CLOSE
        ? { onactivate: { act: 'cancelMenu' } }
        : {}),
      ...control?.on,
      ...(spot.scrolls ? listEvents : {}),
      ...(spot.rowOf === undefined
        ? {}
        : { onactivate: { act: 'pressRow', list: spot.rowOf } }),
    },
  }
}

/** contentOf returns what fills a node's panel. */
function contentOf(
  kind: Kind,
  node: Node,
  sheets: readonly [string, string][],
  links: Links,
): Content {
  switch (kind) {
    case Kind.LABEL:
      return { case: 'label' }
    case Kind.DOCUMENT_OUTPUT:
      return { case: 'text', text: node.documentText ?? '' }
    case Kind.IMAGE:
      return { case: 'image', path: links.image(node.image ?? '') }
    case Kind.LAYOUT: {
      const path = node.layout ?? ''
      const url = links.layout(path)
      return { case: 'layout', path, url, data: node.data ?? '' }
    }
    case Kind.INPUT:
      return { case: 'input' }
    default: {
      // A root's first sheet loads into its own panel.
      const [path, url] = sheets[0] ?? []
      return path === undefined || url === undefined
        ? { case: 'none' }
        : { case: 'sheet', path, url }
    }
  }
}

/** layersOf returns a node's styles, with the transition that covers them all. */
function layersOf(kind: Kind, node: Node, type: string, spot: Spot): Layers {
  // Lay the node's own style over what its kind of panel starts from.
  const entry = kind === Kind.INPUT && node.input?.case === 'textEntry'
  const range = kind === Kind.INPUT && node.input?.case === 'range'
  const own: Styles = {
    ...(type === 'Button' ? buttonRest : {}),
    ...(entry ? entryLook : {}),
    ...(range ? rangeLook : {}),
    ...(kind === Kind.DOCUMENT_INPUT
      ? { width: '360px', height: 'fit-children', flowChildren: 'down' }
      : {}),
    ...(kind === Kind.DOCUMENT_OUTPUT
      ? {
          ...entryLook,
          height: '130px',
          whiteSpace: 'normal',
          overflow: 'squish scroll',
        }
      : {}),
    ...(entry && node.disabled ? entryDisabled : {}),
    ...styleOf(node.style, spot),
    ...(spot.region ? filled(spot.region) : {}),
  }

  // Lay each other style over it.
  const over = (style: Style | undefined) => overlayOf(style, own, spot)
  const hover = over(node.hover)
  const enter = over(node.enter)
  const exit = over(node.exit)
  const cycle = cycleOf(node, over(node.cycle?.style))

  // Ease every property any of them writes. A cycle eases each way when its
  // node sets no transition.
  const transition =
    node.style?.transition ??
    (cycle ? { seconds: cycle.seconds, easing: Easing.EASE_IN_OUT } : undefined)
  const written = { ...own, ...hover, ...enter, ...exit, ...cycle?.style }
  return {
    own: { ...own, ...transitionOf(transition, Object.keys(written)) },
    hover,
    focus: entry ? entryFocused : undefined,
    enter,
    exit,
    exitSeconds: transition?.seconds
      ? clamp(transition.seconds + (transition.delay ?? 0), 0, 120)
      : 0,
    cycle,
  }
}

/** cycleOf returns the cycle a node runs to far, or null for none. */
function cycleOf(node: Node, far: Styles): Cycle | null {
  // A cycle swings at most twenty times a second.
  const { cycle } = node
  if (!cycle || Object.keys(far).length === 0) return null
  return {
    key: JSON.stringify(cycle),
    style: far,
    seconds: clamp(cycle.seconds ?? 0, 0.05, 60),
    count: Math.trunc(clamp(cycle.count ?? 0, 0, 1000)),
  }
}

/** filled returns the style properties that fill region, in screen percents. */
function filled(region: Region): Styles {
  const percent = (value: number | undefined) =>
    `${clamp((value ?? 0) * 100, 0, 100)}%`
  return {
    x: percent(region.left),
    y: percent(region.top),
    width: percent(region.width),
    height: percent(region.height),
  }
}

/** madeWith returns the properties the game reads only as it makes a panel. */
function madeWith(kind: Kind, node: Node): Record<string, string> | undefined {
  const made = propertiesOf(kind, node)
  const focusable = kind === Kind.BUTTON || kind === Kind.INPUT
  return focusable && node.focusOrder
    ? { ...made, acceptsfocus: 'true', tabindex: String(node.focusOrder) }
    : made
}

/** propertiesOf returns a kind's own creation properties. */
function propertiesOf(
  kind: Kind,
  node: Node,
): Record<string, string> | undefined {
  const scaling = node.scaling ? scalings[node.scaling] : undefined
  switch (kind) {
    case Kind.IMAGE:
      return scaling ? { scaling } : undefined
    case Kind.HERO_IMAGE:
      return {
        heroid: String(Math.trunc(finite(node.hero))),
        heroimagestyle: looks[node.heroLook ?? HeroLook.SMALL] ?? 'small',
        scaling: scaling ?? 'stretch-to-fit-preserve-aspect',
      }
    case Kind.AVATAR:
      // A Steam account's id is the low 32 bits of its Steam id.
      return { accountid: String((node.steamId ?? 0n) & 0xffffffffn) }
    case Kind.DOCUMENT_OUTPUT:
      return { allowtextselection: 'true', html: 'false' }
    case Kind.INPUT:
      return inputProperties(node)
    default:
      return undefined
  }
}

/** inputProperties returns an input's bounds and label. */
function inputProperties(node: Node): Record<string, string> | undefined {
  switch (node.input?.case) {
    case 'textEntry': {
      const { maxLength, placeholder } = node.input.value
      return {
        maxchars: String(maxLength || 100),
        ...(placeholder ? { placeholder } : {}),
      }
    }
    case 'slider': {
      // A native slider keeps a position from 0 to 1, so the drawing converts
      // values both ways instead of relying on the panel's bounds.
      const slider: Slider & Track = node.input.value
      const [min, max] = trackRange(slider)
      return {
        class: 'HorizontalSlider',
        direction: 'horizontal',
        min: '0',
        max: '1',
        increment: String(Math.max(0, finite(slider.step)) / (max - min)),
      }
    }
    case 'toggle':
      return { text: node.text ?? '' }
    default:
      return undefined
  }
}

/** handleNames returns a range's handle names, which shape its panel. */
function handleNames(range: Range): string[] {
  return (range.handles ?? []).map((handle) => handle.name ?? '')
}

/** own makes one of the renderer's own parts under the node with id. */
function own(
  id: string,
  name: string,
  type: string,
  style: Styles,
  rest: Partial<Omit<Part, 'layers'>> & Pick<Part, 'name'>,
): Part {
  return {
    key: `${id}~${name}`,
    type,
    identity: '',
    layers: { own: type === 'Button' ? { ...buttonRest, ...style } : style },
    classes: [],
    content: { case: 'none' },
    on: {},
    ...rest,
  }
}

/** caption is the text on the renderer's own buttons. */
const caption: Styles = { color: '#ffefd7', fontSize: '18px' }

/**
 * describeSheet returns the panel nested for a root's later sheet at index. A
 * sheet matches only panels inside the one it loads into, so a later sheet
 * wins. The panel lays its children out as the root does.
 */
export function describeSheet(
  id: string,
  index: number,
  [path, url]: readonly [string, string],
  flow: string,
): Part {
  const style = { width: '100%', height: '100%', flowChildren: flow }
  return own(id, `sheet${index}`, 'Panel', style, {
    name: 'ModlockUiSheet',
    hittest: false,
    content: { case: 'sheet', path, url },
  })
}

/** describeOptions returns a dropdown's options, each named by its index. */
export function describeOptions(id: string, options: readonly string[]) {
  return options.map((text, index) =>
    own(
      id,
      `option${index}`,
      'Label',
      {},
      {
        name: `option${index}`,
        made: { text },
        content: { case: 'option' },
      },
    ),
  )
}

/** MenuView is what a menu's own panels show. */
export interface MenuView {
  readonly open: boolean
  /** label is the opener's text, which hides the opener when empty. */
  readonly label: string
  readonly flow: string
}

/** MenuParts are a menu's own parts: its content, its opener and its text. */
export interface MenuParts {
  readonly content: Part
  readonly opener: Part
  readonly label: Part
}

/** describeMenu returns the panel that holds a menu's content, and its opener. */
export function describeMenu(id: string, view: MenuView): MenuParts {
  return {
    content: own(
      id,
      'content',
      'Panel',
      { width: '100%', height: 'fit-children', flowChildren: view.flow },
      {
        name: 'ModlockMenuContent',
        made: { acceptsfocus: 'true' },
        hittest: false,
        visible: view.open,
        on: { oncancel: { act: 'cancelMenu' } },
      },
    ),
    opener: own(
      id,
      'open',
      'Button',
      { padding: '8px 16px', backgroundColor: '#39342d' },
      {
        name: 'ModlockMenuOpen',
        visible: !view.open && view.label !== '',
        on: { onactivate: { act: 'openMenu' } },
      },
    ),
    label: own(id, 'openLabel', 'Label', caption, {
      name: 'ModlockMenuOpenLabel',
      hittest: false,
      content: { case: 'text', text: view.label },
    }),
  }
}

/** knobWidth is a knob's width in layout units; a knob centers on its value. */
const knobWidth = 16

/** RangeView is where a range's handles are and which one is marked. */
export interface RangeView {
  /** shares holds each handle's share of the track, from 0 to 1. */
  readonly shares: readonly number[]
  /** order lists the handles from the lowest drawn to the topmost. */
  readonly order: readonly number[]
  /** outlined is the handle the keyboard steps while the track has it, or -1. */
  readonly outlined: number
  /** dragging is true while the player drags a handle. */
  readonly dragging: boolean
}

/** describeRange returns a range's rail and its knobs, lowest first. */
export function describeRange(id: string, view: RangeView): Part[] {
  const rail = own(
    id,
    'rail',
    'Panel',
    {
      width: '100%',
      height: '4px',
      verticalAlign: 'center',
      backgroundColor: 'rgba(198, 198, 198, 0.350)',
      borderRadius: '2px',
    },
    { name: 'RangeRail', hittest: false },
  )
  const knobs = view.order.map((handle) =>
    own(
      id,
      `knob${handle}`,
      'Panel',
      {
        width: `${knobWidth}px`,
        height: '100%',
        marginLeft: `${-knobWidth / 2}px`,
        backgroundColor: 'rgba(255, 239, 215, 0.900)',
        borderRadius: '3px',
        x: `${((view.shares[handle] ?? 0) * 100).toFixed(3)}%`,
        ...(handle === view.outlined ? { border: '2px solid #ffffff' } : {}),
      },
      {
        name: 'RangeKnob',
        made: { draggable: 'true' },
        on: {
          DragStart: { act: 'grabHandle', handle },
          DragEnd: { act: 'dropHandle' },
        },
      },
    ),
  )

  // A drag carries a panel the player cannot see, since the knob itself stays
  // on the track.
  const ghost = { width: '1px', height: '1px', opacity: '0' }
  return view.dragging
    ? [rail, ...knobs, own(id, 'ghost', 'Panel', ghost, { name: 'RangeGhost' })]
    : [rail, ...knobs]
}

/** FormView is what a document's form shows. */
export interface FormView {
  readonly placeholder: string
  readonly label: string
  readonly status: string
  /** editable is whether the player can type, and ready whether they can send. */
  readonly editable: boolean
  readonly ready: boolean
}

/** FormParts are a document form's own parts. */
export interface FormParts {
  readonly entry: Part
  readonly submit: Part
  readonly label: Part
  readonly status: Part
}

/**
 * describeForm returns a document's entry, its submit button and its status.
 * The entry takes one character past the document's byte limit, so a pasted
 * value cannot look valid after the game clips it.
 */
export function describeForm(id: string, view: FormView): FormParts {
  return {
    entry: own(
      id,
      'draft',
      'TextEntry',
      {
        width: '100%',
        height: '130px',
        padding: '8px',
        fontSize: '18px',
        color: '#ffefd7',
        backgroundColor: '#1a1a1a',
        border: '1px solid #847c6d',
      },
      {
        name: 'ModlockDocumentDraft',
        made: {
          multiline: 'true',
          maxchars: '262145',
          placeholder: view.placeholder,
        },
        enabled: view.editable,
      },
    ),
    submit: own(
      id,
      'submit',
      'Button',
      { padding: '8px 16px', backgroundColor: '#39342d' },
      {
        name: 'ModlockDocumentSubmit',
        enabled: view.ready,
        on: { onactivate: { act: 'sendDocument' } },
      },
    ),
    label: own(id, 'submitLabel', 'Label', caption, {
      name: 'ModlockDocumentSubmitLabel',
      hittest: false,
      content: { case: 'text', text: view.label },
    }),
    status: own(id, 'status', 'Label', caption, {
      name: 'ModlockDocumentStatus',
      hittest: false,
      content: { case: 'text', text: view.status },
    }),
  }
}
