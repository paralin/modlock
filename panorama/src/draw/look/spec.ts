// A node's spec is the stock panel that draws it: its type and the properties
// the game reads only as the panel is made.

import {
  HeroLook,
  Kind,
  type Node,
  Scaling,
} from '../../../../src/wasm/ui/ui.pb.js'
import { rangeHandles } from '../input/range.js'
import { finite, trackRange } from '../number.js'

/** Control is the control an input draws, as its node names it. */
export type Control = NonNullable<NonNullable<Node['input']>['case']>

/**
 * PanelSpec describes the stock panel a node needs: its input control if any,
 * its Panorama panel type, creation properties, and a serialized key that
 * changes whenever the panel must be recreated.
 */
export interface PanelSpec {
  control: Control | null
  type: string
  properties: Record<string, string> | undefined
  made: string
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

/** controlTypes maps each input's control to the stock panel that draws it. */
const controlTypes: Record<Control, string> = {
  textEntry: 'TextEntry',
  slider: 'Slider',
  toggle: 'ToggleButton',
  dropdown: 'DropDown',
  range: 'Panel',
}

/** specOf returns the stock panel a node of kind needs. */
export function specOf(kind: Kind, node: Node): PanelSpec {
  const control = kind === Kind.INPUT ? (node.input?.case ?? null) : null
  const properties = focusable(kind, node, madeWith(kind, node))
  return {
    control,
    type: control ? controlTypes[control] : (panelTypes[kind] ?? 'Panel'),
    properties,
    made: JSON.stringify([
      kind,
      properties,
      node.documentInput?.placeholder,
      node.input?.case === 'dropdown' ? node.input.value.options : null,
      node.input?.case === 'range' ? rangeHandles(node.input.value) : null,
    ]),
  }
}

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

/**
 * madeWith returns the properties a node's panel is made with, which the game
 * reads only then: an image's scaling, a hero image's hero, picture and
 * scaling, an avatar's account, and an input's bounds and label. Other panels
 * take none.
 */
function madeWith(kind: Kind, node: Node): Record<string, string> | undefined {
  const scaling = node.scaling ? scalings[node.scaling] : undefined
  switch (kind) {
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
      return controlMadeWith(node)
    default:
      return kind === Kind.IMAGE && scaling ? { scaling } : undefined
  }
}

/**
 * focusable adds a control's place in the navigation order to the
 * properties its panel is made with, since the game reads it only then.
 */
function focusable(
  kind: Kind,
  node: Node,
  made: Record<string, string> | undefined,
): Record<string, string> | undefined {
  const control = kind === Kind.BUTTON || kind === Kind.INPUT
  if (!control || !node.focusOrder) return made
  return { ...made, acceptsfocus: 'true', tabindex: String(node.focusOrder) }
}

/**
 * controlMadeWith returns the properties an input's panel is made with: an
 * entry's limit and placeholder, a slider's range and step, and a toggle's
 * label.
 */
function controlMadeWith(node: Node): Record<string, string> | undefined {
  switch (node.input?.case) {
    case 'textEntry': {
      const entry = node.input.value
      const made: Record<string, string> = {
        maxchars: String(entry.maxLength || 100),
      }
      if (entry.placeholder) {
        made.placeholder = entry.placeholder
      }
      return made
    }
    case 'slider': {
      // Native sliders keep a normalized value. Convert both directions at
      // the renderer boundary rather than relying on creation attributes.
      const slider = node.input.value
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
