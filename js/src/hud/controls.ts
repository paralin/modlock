// The controls of the HUD kit: the game's menu buttons, with its hover and press
// sounds, and the tabs, chips, stepper and switch that choose and set values.

import type { Player } from '../host.gen.js'
import { motion, shades, sizes, sounds, tones } from '../theme.js'
import type { Child, UiElement } from '../ui/element-types.js'
import type { Style } from '../ui/style-types.js'
import { element } from './text.js'

/** ActionProps make a button in the game's menu look. */
export interface ActionProps {
  /**
   * kind is 'primary' for the one action a screen leads with, 'secondary' for
   * the rest, 'quiet' for an action that should not draw the eye, and
   * 'danger' for one that ends or leaves something.
   */
  kind?: 'primary' | 'secondary' | 'quiet' | 'danger'
  /** disabled dims the action and takes no presses. */
  disabled?: boolean
  onPress?: (player: Player) => void
  style?: Style
  children?: Child
}

/** ActionLook is one kind of action's fill, edge and text, idle and hovered. */
interface ActionLook {
  idle: Style
  hover: Style
  text: string
}

/** actionLooks are each kind of action's look. */
const actionLooks: Record<NonNullable<ActionProps['kind']>, ActionLook> = {
  primary: {
    idle: { background: tones.text },
    hover: { background: shades.white },
    text: shades.ink,
  },
  secondary: {
    idle: {
      background: shades.raised,
      borderWidth: 1,
      borderColor: shades.faint,
    },
    hover: { background: shades.lit, borderColor: tones.text },
    text: tones.text,
  },
  quiet: {
    idle: { background: shades.clear },
    hover: { background: shades.raised },
    text: shades.quiet,
  },
  danger: {
    idle: {
      background: shades.raised,
      borderWidth: 1,
      borderColor: shades.dangerEdge,
    },
    hover: { background: shades.dangerWash, borderColor: tones.danger },
    text: tones.danger,
  },
}

/**
 * Action is a button in the game's menu look: capitals on a fill that lights
 * as the pointer enters, with the main menu's hover and press sounds.
 */
export function Action(props: ActionProps): UiElement {
  const look = actionLooks[props.kind ?? 'secondary']
  const label = element(
    'label',
    {
      face: 'block',
      fontSize: 16,
      uppercase: true,
      letterSpacing: 1,
      color: look.text,
      horizontalAlign: 'center',
      verticalAlign: 'center',
      noWrap: true,
    },
    props.children,
  )
  return {
    type: 'button',
    props: {
      style: {
        height: sizes.control,
        padding: [0, 14],
        borderRadius: sizes.radius,
        transition: motion.hover,
        ...look.idle,
        ...(props.disabled ? { opacity: 0.4 } : {}),
        ...props.style,
      },
      hover: props.disabled ? undefined : look.hover,
      hoverSound: props.disabled ? undefined : sounds.hover,
      sound: sounds.press,
      disabled: props.disabled,
      onPress: props.onPress,
      children: label,
    },
  }
}

/**
 * control is the button every choice control draws: the kit's hover and press
 * sounds, and a transition to its hover look. Its box stays the same size in
 * every state, so neighbors never move under the pointer.
 */
function control(
  style: Style,
  hover: Style | undefined,
  onPress: ((player: Player) => void) | undefined,
  children: Child,
): UiElement {
  return {
    type: 'button',
    props: {
      style: { transition: motion.hover, ...style },
      hover,
      hoverSound: sounds.hover,
      sound: sounds.press,
      onPress,
      children,
    },
  }
}

/** controlText is a control's centered one-line text. */
function controlText(text: Child, color: string, block: boolean): UiElement {
  return element(
    'label',
    {
      face: block ? 'block' : 'body',
      fontSize: block ? 15 : 16,
      uppercase: block,
      letterSpacing: block ? 1 : 0,
      color,
      horizontalAlign: 'center',
      verticalAlign: 'center',
      noWrap: true,
    },
    text,
  )
}

/** TabsProps choose one page of a screen. */
export interface TabsProps {
  /** tabs are the pages' names, in order. */
  tabs: readonly string[]
  /** selected is the index of the page the screen shows. */
  selected: number
  onSelect?: (player: Player, index: number) => void
  style?: Style
}

/**
 * Tabs is a row of equal tabs across its width, each a name over a rule: the
 * selected tab's name lit over an accent rule, the rest quiet over a hairline.
 */
export function Tabs(props: TabsProps): UiElement {
  const { onSelect } = props
  return element(
    'panel',
    { flow: 'right', width: 'fill', ...props.style },
    props.tabs.map((name, index) => {
      const on = index === props.selected
      return control(
        { flow: 'down', width: 'fill', height: sizes.control + 8 },
        on ? undefined : { background: shades.raised },
        onSelect && ((player) => onSelect(player, index)),
        [
          element(
            'panel',
            { width: 'fill', height: sizes.control + 5 },
            controlText(name, on ? tones.text : shades.quiet, true),
          ),
          element('panel', {
            width: 'fill',
            height: 3,
            background: on ? tones.accent : shades.hairline,
          }),
        ],
      )
    }),
  )
}

/** ChipsProps choose one of a few options. */
export interface ChipsProps {
  /** options are the choices' names, in order. */
  options: readonly string[]
  /** selected is the index of the chosen option, or -1 for none. */
  selected: number
  onSelect?: (player: Player, index: number) => void
  style?: Style
}

/**
 * Chips is a row of outlined options. The chosen chip fills with the accent's
 * wash under an accent edge, and the rest light as the pointer enters.
 */
export function Chips(props: ChipsProps): UiElement {
  const { onSelect } = props
  return element(
    'panel',
    { flow: 'right', ...props.style },
    props.options.map((name, index) => {
      const on = index === props.selected
      return control(
        {
          height: sizes.control,
          padding: [0, 12],
          margin: [0, index === props.options.length - 1 ? 0 : 8, 0, 0],
          borderRadius: sizes.radius,
          borderWidth: 1,
          borderColor: on ? tones.accent : shades.hairline,
          background: on ? shades.chosen : shades.clear,
        },
        on
          ? undefined
          : { background: shades.raised, borderColor: shades.faint },
        onSelect && ((player) => onSelect(player, index)),
        controlText(name, tones.text, false),
      )
    }),
  )
}

/** StepperProps step through a list of values. */
export interface StepperProps {
  /** value is the current value's name. */
  value: string
  /** onStep is called with -1 for the left arrow and 1 for the right. */
  onStep?: (player: Player, step: -1 | 1) => void
  style?: Style
}

/**
 * Stepper is a value between two arrows, each a full control square, so a
 * player steps through a list without a menu. It fills its width unless its
 * style says otherwise.
 */
export function Stepper(props: StepperProps): UiElement {
  const { onStep } = props
  const arrow = (glyph: string, step: -1 | 1) =>
    control(
      {
        width: sizes.control,
        height: sizes.control,
        background: shades.raised,
        borderRadius: sizes.radius,
      },
      { background: shades.lit },
      onStep && ((player) => onStep(player, step)),
      element(
        'label',
        {
          fontSize: 30,
          bold: true,
          color: tones.text,
          horizontalAlign: 'center',
          verticalAlign: 'center',
          margin: [0, 0, 3, 0],
        },
        glyph,
      ),
    )
  return element('panel', { flow: 'right', width: 'fill', ...props.style }, [
    arrow('‹', -1),
    element(
      'panel',
      {
        width: 'fill',
        height: sizes.control,
        margin: [0, 4],
        background: shades.plate,
        borderRadius: sizes.radius,
        borderWidth: 1,
        borderColor: shades.hairline,
      },
      controlText(props.value, tones.text, false),
    ),
    arrow('›', 1),
  ])
}

/** SwitchProps turn one setting on or off. */
export interface SwitchProps {
  on: boolean
  /** onToggle is called with the state a press asks for. */
  onToggle?: (player: Player, on: boolean) => void
  style?: Style
  /** children name the setting, beside the switch. */
  children?: Child
}

/**
 * Switch is a track whose knob sits right on an accent fill when on and left
 * on a lit fill when off, beside the setting's name.
 */
export function Switch(props: SwitchProps): UiElement {
  const { on, onToggle } = props
  return control(
    { flow: 'right', height: sizes.rowControl, ...props.style },
    undefined,
    onToggle && ((player) => onToggle(player, !on)),
    [
      element(
        'panel',
        {
          width: 36,
          height: 20,
          verticalAlign: 'center',
          borderRadius: 10,
          background: on ? tones.accent : shades.lit,
          transition: motion.hover,
        },
        element('panel', {
          width: 14,
          height: 14,
          margin: 3,
          borderRadius: 7,
          horizontalAlign: on ? 'right' : 'left',
          background: on ? tones.onAccent : shades.quiet,
        }),
      ),
      props.children === undefined
        ? null
        : element(
            'panel',
            { verticalAlign: 'center', margin: [0, 0, 0, 8] },
            element(
              'label',
              { fontSize: 16, color: on ? tones.text : shades.quiet },
              props.children,
            ),
          ),
    ],
  )
}
