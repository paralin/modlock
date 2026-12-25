// place turns the elements a mod draws into the nodes a player's game draws,
// adding each to the layout it is given.

import {
  Kind,
  type Menu,
  MenuMode,
  type Binding as BindingNode,
  type Node,
} from '../../../src/wasm/ui/ui.pb.js'
import type { Player, RangeEvent } from '../host.gen.js'
import { itemId } from '../item-id.js'
import { connection } from '../players.js'
import type {
  Binding,
  ChangeHandler,
  Child,
  Props,
  UiElement,
} from './element-types.js'
import { Layout } from './layout.js'
import { listRows } from './list.js'
import {
  classes,
  clock,
  cycle,
  denseRecords,
  focus,
  isElement,
  isList,
  looks,
  scaling,
  text,
  variables,
  wireStyle,
} from './wire.js'

/** fragment is the type of a component's element. */
export const fragment = 'fragment'

/** place lays out child at place in layout and returns its nodes' ids. */
export function place(layout: Layout, child: Child, at: string): string[] {
  // Lay out empty values, lists, text, and the fragments components return.
  if (child === null || child === undefined || typeof child === 'boolean') {
    return []
  }
  if (isList(child)) {
    return child.flatMap((item, index) => {
      const key = isElement(item) ? item.key : undefined
      return place(
        layout,
        item,
        key === undefined ? `${at},${index}` : `${at},=${key}`,
      )
    })
  }
  if (!isElement(child)) {
    const node: Node = {
      id: layout.id(at),
      kind: Kind.LABEL,
      text: String(child),
    }
    layout.add(node)
    return [node.id!]
  }

  // Reuse an element drawn there last time, or lay it out and note what it
  // made.
  const reused = layout.reuse(child, at)
  if (reused) return reused
  const mark = layout.mark()
  const top =
    child.type === fragment
      ? place(layout, child.props.children, `${at}>`)
      : intrinsic(layout, child, at)
  layout.placed(child, at, mark, top)
  return top
}

/** intrinsic lays out an intrinsic element at place in layout. */
function intrinsic(layout: Layout, child: UiElement, at: string): string[] {
  // Build the node's common fields, then its kind's.
  const props = child.props
  const node = denseRecords
    ? denseNode(layout, props, at)
    : sparseNode(layout, props, at)
  switch (child.type) {
    case 'label':
      node.kind = Kind.LABEL
      node.text = text(props.children)
      node.token = props.token
      node.variables = variables(props.variables)
      node.clock = clock(props.clock)
      break
    case 'menu':
      node.kind = Kind.MENU
      node.menu = menu(props)
      node.children = place(layout, props.children, `${at}/`)
      break
    case 'menuClose':
      node.kind = Kind.MENU_CLOSE
      node.children = place(layout, props.children, `${at}/`)
      break
    case 'documentInput':
      documentInput(layout, node, props)
      break
    case 'documentOutput':
      node.kind = Kind.DOCUMENT_OUTPUT
      node.documentText = props.text
      break
    case 'avatar':
      node.kind = Kind.AVATAR
      node.steamId = props.steamId
      break
    case 'entry':
    case 'slider':
    case 'toggle':
    case 'dropdown':
    case 'range':
      input(layout, node, child.type, props)
      break
    case 'list':
      list(layout, node, props)
      break
    case 'image':
      node.kind = Kind.IMAGE
      node.image = props.src ?? ''
      node.scaling = scaling(props.scaling)
      break
    case 'hero':
      node.kind = Kind.HERO_IMAGE
      node.hero = props.hero
      node.heroLook = props.look === undefined ? undefined : looks[props.look]
      node.scaling = scaling(props.scaling)
      break
    case 'button':
      button(layout, node, props)
      node.children = place(layout, props.children, `${at}/`)
      break
    case 'layout':
      authored(layout, node, props)
      break
    default:
      node.kind = Kind.PANEL
      node.children = place(layout, props.children, `${at}/`)
  }
  layout.add(node)
  return [node.id!]
}

/** menu returns how a menu opens and what its opener says. */
function menu(props: Props): Menu {
  return {
    mode:
      props.mode === 'hold'
        ? MenuMode.HOLD
        : props.mode === 'toggle'
          ? MenuMode.TOGGLE
          : MenuMode.MANUAL,
    openLabel: props.openLabel,
    openRequest: props.openRequest,
    priority: props.priority,
  }
}

/**
 * documentInput lays out a document's draft from props in node. One nobody
 * takes the document of is disabled.
 */
function documentInput(layout: Layout, node: Node, props: Props): void {
  // Describe the draft and its button.
  node.kind = Kind.DOCUMENT_INPUT
  node.documentInput = {
    placeholder: props.placeholder,
    submitLabel: props.submitLabel,
  }
  node.disabled = props.disabled || !props.onSubmit

  // Take its documents only while it is enabled.
  if (props.onSubmit && !node.disabled) {
    layout.handle(node.id!).document = {
      submit: props.onSubmit,
      fail: props.onFailure,
    }
  }
}

/** list lays out a list from props in node, whose rows its window sends. */
function list(layout: Layout, node: Node, props: Props): void {
  // Describe the rows' look, and leave the rows themselves to the window.
  node.kind = Kind.LIST
  node.list = {
    rowHeight: props.rowHeight,
    row: template(props.row),
    focusStyle: wireStyle(props.focusStyle),
    selectedStyle: wireStyle(props.selectedStyle),
    selected: typeof props.selected === 'string' ? props.selected : undefined,
  }
  layout.list(node.id!, { rows: listRows(props.rows ?? []), node })

  // Hear the row the player chooses.
  if (props.onChange) {
    layout.handle(node.id!).change = { handler: props.onChange }
  }
}

/** button describes a button from props in node, all but its children. */
function button(layout: Layout, node: Node, props: Props): void {
  // Describe the button and its place in the focus order.
  node.kind = Kind.BUTTON
  node.sound = props.sound
  node.disabled = props.disabled
  if (props.submits) node.submits = true
  focus(node, props)

  // A disabled button's press runs nothing, whoever sends it.
  if (props.onPress && !props.disabled) {
    layout.handle(node.id!).press = { handler: props.onPress }
  }
}

/** authored lays out a layout of the mod's content addon from props in node. */
function authored(layout: Layout, node: Node, props: Props): void {
  // Name the layout and the data its script reads.
  node.kind = Kind.LAYOUT
  node.layout = props.src ?? ''
  node.data = props.data === undefined ? '' : (JSON.stringify(props.data) ?? '')

  // Hear its script's presses, then bind the panels the mod names.
  if (props.onAction) {
    layout.handle(node.id!).action = { handler: props.onAction }
  }
  node.bindings = bindings(layout, node.id!, props.bindings)
}

/**
 * template lays row out as a list's row template: its own nodes, the root
 * named "".
 */
function template(row: Child): Node[] {
  // Lay the row out alone, then rename its root.
  const own = new Layout(undefined, {
    parts: new Map(),
    root: { node: {}, encoded: '' },
    next: 0,
  })
  const top = place(own, row, '')
  if (top.length !== 1) return []
  const nodes = own.nodes()
  for (const node of nodes) {
    if (node.id === top[0]) node.id = ''
  }
  return nodes
}

/** sparseNode builds a node's common fields, only those props sets. */
function sparseNode(layout: Layout, props: Props, at: string): Node {
  // Name the node and style it.
  const node: Node = { id: layout.id(at) }
  if (props.style !== undefined) node.style = wireStyle(props.style)
  if (props.hover !== undefined) node.hover = wireStyle(props.hover)
  if (props.enter !== undefined) node.enter = wireStyle(props.enter)
  if (props.exit !== undefined) node.exit = wireStyle(props.exit)
  if (props.cycle !== undefined) node.cycle = cycle(props.cycle)
  if (props.class !== undefined) node.classes = classes(props.class)

  // Give it what it shows on hover, the item or ability it names, and
  // whether chat hides it.
  if (props.tooltip !== undefined) node.tooltip = props.tooltip
  if (props.hoverSound !== undefined) node.hoverSound = props.hoverSound
  if (props.measure !== undefined) node.measure = props.measure
  if (props.item) node.item = itemId(props.item)
  if (props.ability?.name) {
    node.ability = itemId(props.ability.name)
    node.abilityPlayer = props.ability.player.slot
  }
  if (props.hideInChat) node.hideInChat = true
  if (props.speaking) node.speaking = speakingName(props.speaking)
  return node
}

/** denseNode builds a node's common fields, every one present (useDenseUiRecords). */
function denseNode(layout: Layout, props: Props, at: string): Node {
  return {
    id: layout.id(at),
    style: wireStyle(props.style),
    hover: wireStyle(props.hover),
    tooltip: props.tooltip,
    item: props.item ? itemId(props.item) : undefined,
    ability: props.ability?.name ? itemId(props.ability.name) : undefined,
    abilityPlayer: props.ability?.name ? props.ability.player.slot : undefined,
    hoverSound: props.hoverSound,
    enter: wireStyle(props.enter),
    exit: wireStyle(props.exit),
    cycle: cycle(props.cycle),
    classes: classes(props.class),
    hideInChat: props.hideInChat || undefined,
    speaking: props.speaking ? speakingName(props.speaking) : undefined,
  }
}

/** input lays out an input of kind from props in node. */
function input(
  layout: Layout,
  node: Node,
  kind: 'entry' | 'slider' | 'toggle' | 'dropdown' | 'range',
  props: Props,
): void {
  // A disabled input's change runs nothing, whoever sends it.
  node.kind = Kind.INPUT
  node.disabled = props.disabled
  focus(node, props)
  if (kind === 'range' && !props.disabled) {
    if (props.onChange || props.onHold || props.onMove) {
      layout.handle(node.id!).change = { handler: held(props) }
    }
  } else if (props.onChange && !props.disabled) {
    layout.handle(node.id!).change = { handler: props.onChange }
  }

  // Each control carries its value and its bounds.
  switch (kind) {
    case 'entry':
      node.input = {
        case: 'textEntry',
        value: {
          text: String(props.value ?? ''),
          placeholder: props.placeholder,
          maxLength: props.maxLength,
        },
      }
      break
    case 'slider':
      if (props.onWheel && !props.disabled) {
        layout.handle(node.id!).wheel = { handler: props.onWheel }
      }
      node.input = {
        case: 'slider',
        value: {
          value: Number(props.value ?? 0),
          min: props.min,
          max: props.max,
          step: props.step,
          wheel: !!props.onWheel && !props.disabled,
        },
      }
      break
    case 'toggle':
      node.text = text(props.children)
      node.input = { case: 'toggle', value: { on: props.on } }
      break
    case 'dropdown':
      node.input = {
        case: 'dropdown',
        value: {
          options: [...(props.options ?? [])],
          selected:
            typeof props.selected === 'number' ? props.selected : undefined,
        },
      }
      break
    case 'range':
      node.input = {
        case: 'range',
        value: {
          handles: (props.handles ?? []).map((handle) => ({
            name: handle.name,
            value: Number(handle.value),
          })),
          min: props.min,
          max: props.max,
          step: props.step,
        },
      }
  }
}

/**
 * bindings encodes a layout's bindings in their panels' order, so a redraw
 * sends the same node, and keeps each bound press's handler among the node's
 * handlers.
 */
function bindings(
  layout: Layout,
  node: string,
  value: Readonly<Record<string, Binding>> | undefined,
): BindingNode[] {
  // Encode each binding, its press as a flag.
  const encoded: BindingNode[] = []
  for (const [panel, binding] of Object.entries(value ?? {}).sort(([a], [b]) =>
    a < b ? -1 : a > b ? 1 : 0,
  )) {
    encoded.push({
      panel,
      text: binding.text,
      token: binding.token,
      variables: variables(binding.variables),
      visible: binding.visible,
      classes: classes(binding.class),
      style: wireStyle(binding.style),
      image: binding.src,
      press: binding.onPress !== undefined,
    })

    // Keep the press's handler under its panel.
    if (binding.onPress) {
      const handlers = layout.handle(node)
      const bound = handlers.bound ?? new Map()
      bound.set(panel, { handler: binding.onPress })
      handlers.bound = bound
    }
  }
  return encoded
}

/**
 * speakingName is the name the player's game knows a speaker by: their
 * name in its top bar, which is their connection's. A speaker with no name
 * yet gets one nobody holds, so the element stays hidden.
 */
function speakingName(player: Player): string {
  return connection(player)?.name || `#${player.slot}`
}

/**
 * held returns a range's change handler: a move reaches onMove with every
 * handle's value, each other phase of a hold reaches onHold, and a release
 * also reaches onChange.
 */
function held(props: Props): ChangeHandler {
  return (player: Player, event: RangeEvent) => {
    if (event.phase === 'moved') {
      props.onMove?.(player, event.values)
      return
    }
    if (event.phase) props.onHold?.(player, event.handle, event.phase)
    if (event.phase === 'released') props.onChange?.(player, event.values)
  }
}
