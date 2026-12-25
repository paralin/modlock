// Text, the HUD kit's label, and the two builders every component of the kit
// uses.

import { type TextRole, type Tone, tones, types } from '../theme.js'
import type { Child, Clock, UiElement } from '../ui/element-types.js'
import type { Style } from '../ui/style-types.js'

/**
 * element builds a panel or label for the kit's components; a later style
 * overrides an earlier one.
 */
export function element(
  type: 'panel' | 'label',
  style: Style,
  children?: Child,
  key?: string,
): UiElement {
  return { type, props: { style, children }, key }
}

/**
 * arriving eases a component in from slightly smaller and fades it out as it
 * goes, over a quarter second.
 */
export function arriving(component: UiElement, from: Style): UiElement {
  return {
    ...component,
    props: {
      ...component.props,
      style: {
        transition: { seconds: 0.25, easing: 'out' },
        ...component.props.style,
      },
      enter: { opacity: 0, ...from },
      exit: { opacity: 0 },
    },
  }
}

/** TextProps set one label in a type role and tone. */
export interface TextProps {
  role: TextRole
  /** tone colors the text; a label is muted and the rest are text. */
  tone?: Tone
  /**
   * plated marks text on a plate or pill, which takes no shadow: on the dark
   * plate a shadow only smears the glyphs.
   */
  plated?: boolean
  /** clock counts the text's time in the player's game in place of children. */
  clock?: Clock
  style?: Style
  children?: Child
}

/** Text is one label in a type role, over the soft shadow unless plated. */
export function Text(props: TextProps): UiElement {
  const type = types[props.role]
  const text = element(
    'label',
    {
      face: type.face,
      fontSize: type.size,
      uppercase: type.uppercase,
      shadow: !props.plated,
      color: tones[props.tone ?? (props.role === 'label' ? 'muted' : 'text')],
      horizontalAlign: 'center',
      textAlign: 'center',
      ...props.style,
    },
    props.children,
  )
  return props.clock
    ? { ...text, props: { ...text.props, clock: props.clock } }
    : text
}
