// The tree drawer draws the nodes of one mod's tree, from the root down. Each
// node keeps the panel it had while that panel can still show it, and gets a
// new one otherwise; a node the tree dropped eases out before its panel goes.

import {
  type Flow,
  Kind,
  type Node,
  type Range,
} from '../../../src/wasm/ui/ui.pb.js'
import type { LabelClocks } from './clock.js'
import { soundOf } from './cues.js'
import type { Drawn } from './drawn.js'
import { isGated } from './gate.js'
import type { Change, InputControls } from './input/controls.js'
import type { Documents } from './input/document.js'
import { RangeControl } from './input/range.js'
import { LayoutBindings } from './layout/binding.js'
import { type LayoutLoader, subtree } from './layout/loader.js'
import type { Menus, Surface } from './menu.js'
import { classNames, type Painter, reclass } from './look/paint.js'
import type { Panel, Panorama } from './panel.js'
import {
  keeps,
  type Place,
  type Plan,
  takesPointer,
  type TimedLook,
} from './plan.js'
import { styleOf } from './look/css.js'
import { specOf } from './look/spec.js'
import { layerOf, lookOf, type NodeLook } from './look/style.js'
import type { ModTimelines } from './timeline.js'

/**
 * Pass is one drawing of a mod's tree: its nodes, those drawn before and those
 * drawn now.
 */
export interface Pass {
  readonly mod: string
  readonly run: bigint
  readonly nodes: ReadonlyMap<string, Node>
  readonly previous: ReadonlyMap<string, Drawn>
  readonly drawn: Map<string, Drawn>
}

/** TreeParts are the parts of the drawing that each draw one side of a node. */
export interface TreeParts {
  readonly panorama: Panorama
  readonly painter: Painter
  readonly loader: LayoutLoader
  readonly inputs: InputControls
  readonly documents: Documents
  readonly menus: Menus
  readonly clocks: LabelClocks
  readonly timelines: ModTimelines
}

/** TreeHost answers what the player does with a node's panel once it is drawn. */
export interface TreeHost {
  /** current returns the node as last drawn while it still holds panel. */
  current(mod: string, id: string, panel: Panel): Drawn | undefined
  /** accepts reports whether a node of menu, if any, takes input now. */
  accepts(menu: Surface | undefined): boolean
  /** stock reports whether a stock overlay holds the player's input. */
  stock(): boolean
  /** point answers the pointer entering or leaving a node's panel. */
  point(mod: string, id: string, over: boolean): void
  /** activate answers a press on a button's panel. */
  activate(mod: string, id: string, panel: Panel): void
  /** act answers a press on the panel a layout node's binding names action. */
  act(mod: string, id: string, action: string): void
  /** change reports a change the player made to an input. */
  change?: Change
}

/** TreeDrawer draws the nodes of the mods' trees and takes them down. */
export class TreeDrawer {
  constructor(
    private readonly parts: TreeParts,
    private readonly host: TreeHost,
  ) {}

  /**
   * draw draws a node at a place, then its children in order, and returns
   * its panel.
   */
  draw(pass: Pass, node: Node, place: Place): Panel {
    // Keep the node's last panel if it can show what the node asks for now,
    // or make one.
    const { mod } = pass
    const plan = this.plan(mod, node, place)
    const old = pass.previous.get(plan.id)
    const kept = old && keeps(old, plan, place.parent) ? old : undefined
    if (old && !kept && old.panel.IsValid()) {
      this.parts.loader.notifyUnloading(subtree(pass.previous, old))
      this.delete(old)
    }
    const panel = kept?.panel ?? this.make(mod, node, plan, place.parent)

    // Record the node before its content, whose events look it up.
    const drawn = this.record(mod, node, place, plan, panel, old, kept)
    pass.drawn.set(plan.id, drawn)
    if (kept && isGated(kept) && !isGated(drawn)) panel.visible = true

    // Show its content and its look, and start what moves.
    this.show(mod, node, plan, drawn, kept)
    this.parts.painter.paint(drawn)
    this.parts.painter.retip(drawn, kept)
    const entering = !kept && Object.keys(plan.look.enter).length !== 0
    this.parts.painter.animate(mod, plan.id, drawn, entering, kept)
    this.drawChildren(pass, node, plan, drawn)
    return panel
  }

  /**
   * retire takes down the nodes of pass that no parent reaches any more: each
   * panel eases out to its exit style, and a child of a panel that also leaves
   * goes with it.
   */
  retire(pass: Pass): void {
    const gone = [...pass.previous]
      .filter(([id, old]) => !pass.drawn.has(id) && old.panel.IsValid())
      .map(([, old]) => old)
    this.parts.loader.notifyUnloading(gone)
    const leaving = new Set(gone.map((old) => old.panel))
    for (const old of gone) {
      if (leaving.has(old.parent)) {
        this.parts.painter.untip(old)
        this.parts.loader.deleted([old])
      } else {
        this.leave(old)
      }
    }
  }

  /**
   * clear deletes every panel of trees, each the drawn nodes of a UI lifetime
   * that ended: all layouts hear of it before the first panel goes.
   */
  clear(trees: readonly ReadonlyMap<string, Drawn>[]): void {
    this.parts.loader.notifyUnloading(
      trees.flatMap((nodes) => [...nodes.values()]),
    )
    for (const nodes of trees) {
      for (const each of nodes.values()) this.parts.painter.untip(each)
      nodes.get('')?.panel.DeleteAsync(0)
      this.parts.loader.deleted(nodes.values())
    }
  }

  /** retime paints the look the mod's timelines now give a drawn node. */
  retime(mod: string, drawn: Drawn): void {
    const { measure, style, parentFlow } = drawn
    this.parts.painter.retime(
      drawn,
      this.timed(mod, measure, style, parentFlow),
    )
  }

  /** plan resolves what a node asks of its panel at a place. */
  private plan(mod: string, node: Node, place: Place): Plan {
    // A root is always a plain panel, and the only node with sheets.
    const id = node.id ?? ''
    const kind = id === '' ? Kind.PANEL : (node.kind ?? Kind.PANEL)
    const spec = specOf(kind, node)
    const look = lookOf(kind, node, spec, place.region, place.flow)
    return {
      id,
      kind,
      layout:
        kind === Kind.LAYOUT
          ? this.parts.loader.layoutURL(mod, node.layout ?? '')
          : null,
      sheets: id === '' ? this.parts.loader.sheets(mod, node.sheets ?? []) : [],
      spec,
      look,
      timed: this.timed(mod, node.measure ?? '', look.style, place.flow),
    }
  }

  /**
   * make makes a node's panel and listens to it. The panel's events look the
   * node up as last drawn, so they follow its later changes.
   */
  private make(mod: string, node: Node, plan: Plan, parent: Panel): Panel {
    // Pass creation properties only when there are some.
    const { id, kind, layout } = plan
    const { type, properties, control } = plan.spec
    const name =
      id === '' ? `ModlockUi_${mod.replace(/\W/g, '_')}` : 'ModlockUiNode'
    const panel = properties
      ? this.parts.panorama.CreatePanel(type, parent, name, properties)
      : this.parts.panorama.CreatePanel(type, parent, name)

    // A layout's own script listens to its panel.
    if (kind === Kind.BUTTON) {
      panel.SetPanelEvent('onactivate', () =>
        this.host.activate(mod, id, panel),
      )
    } else if (kind === Kind.MENU_CLOSE) {
      panel.SetPanelEvent('onactivate', () => {
        const menu = this.host.current(mod, id, panel)?.menu
        if (menu) this.parts.menus.cancel(menu)
      })
    }
    if (control) this.parts.inputs.listen(mod, id, panel, node)
    if (!layout) {
      panel.SetPanelEvent('onmouseover', () => this.host.point(mod, id, true))
      panel.SetPanelEvent('onmouseout', () => this.host.point(mod, id, false))
    }
    return panel
  }

  /**
   * record loads a node's layout or sheets and its classes into its panel, and
   * returns the node as drawn. old is the node as drawn before, and kept is
   * old when the node keeps its panel.
   */
  private record(
    mod: string,
    node: Node,
    place: Place,
    plan: Plan,
    panel: Panel,
    old: Drawn | undefined,
    kept: Drawn | undefined,
  ): Drawn {
    // Load the layout with its data, then bind the panels the mod names in it.
    const { kind, layout, look, spec, timed } = plan
    const loaded = layout
      ? this.parts.loader.load(mod, node, panel, layout, kept)
      : false
    const bindings = loaded
      ? (kept?.bindings ?? this.bindLayout(mod, node, panel))
      : null
    bindings?.draw(node.bindings ?? [])

    // Load a new root's sheets, whose nested panels lay the root's children
    // out as the root does.
    const nested =
      kept?.nested ?? this.parts.loader.loadSheets(mod, panel, plan.sheets)
    const flow = look.style.flowChildren
    if (!kept || kept.style.flowChildren !== flow) {
      for (const each of nested) {
        this.parts.painter.write(each, 'flowChildren', flow ?? 'none')
      }
    }

    // Add the node's new classes and its timelines', and remove the ones
    // both dropped.
    const classes = classNames(new Set(node.classes ?? []))
    reclass(panel, kept ? [...kept.classes, ...kept.timedClasses] : [], [
      ...classes,
      ...timed.classes,
    ])

    return {
      // The panel, and what decides whether the next draw keeps it.
      panel,
      parent: place.parent,
      menu: place.menu,
      made: spec.made,
      layout,
      sheets: JSON.stringify(plan.sheets),
      nested,
      loaded,
      unloading: false,
      data: node.data ?? '',
      bindings,

      // Its look: a kept panel keeps its phase while its cycle stays, and a
      // new one starts from its enter style.
      style: look.style,
      hover: look.hover,
      exit: look.exit,
      exitSeconds: look.exitSeconds,
      cycle: look.cycle,
      phase: this.phase(look, kept),
      parentFlow: place.flow,
      classes,
      timed: timed.style,
      timedClasses: timed.classes,
      written: kept?.written ?? {},

      // What it answers the pointer and the keyboard with.
      over: old?.over ?? false,
      focused: kept?.focused ?? false,
      tooltip: node.tooltip ?? '',
      item: node.item ?? 0,
      ability: node.ability ?? 0,
      abilityPlayer: node.abilityPlayer ?? 0,
      tipped: kept?.tipped ?? '',
      sound: soundOf(node.sound),
      hoverSound: soundOf(node.hoverSound),
      disabled:
        (kind === Kind.BUTTON || kind === Kind.INPUT) && !!node.disabled,
      submits: kind === Kind.BUTTON && !!node.submits,

      // Its input, and the mod's value of it.
      control: spec.control,
      slider:
        node.input?.case === 'slider' ? { ...node.input.value } : undefined,
      range: kept?.range ?? null,
      value: spec.control ? JSON.stringify(node.input?.value) : '',

      // What else it follows.
      clock:
        kind === Kind.LABEL && node.clock
          ? this.parts.clocks.wind(node, kept?.clock)
          : null,
      hideInChat: !!node.hideInChat,
      speaking: node.speaking ?? '',
      measure: node.measure ?? '',
    }
  }

  /** phase returns the layer a node's panel starts this draw with. */
  private phase(
    look: NodeLook,
    kept: Drawn | undefined,
  ): Record<string, string> {
    if (!kept) return this.parts.panorama.Schedule ? look.enter : {}
    return kept.cycle?.key === look.cycle?.key ? kept.phase : {}
  }

  /** show writes a node's content into its panel, and what input it takes. */
  private show(
    mod: string,
    node: Node,
    plan: Plan,
    drawn: Drawn,
    kept: Drawn | undefined,
  ): void {
    // A layout's own root decides whether it takes the pointer.
    const { panel, menu } = drawn
    if (!plan.layout) panel.hittest = takesPointer(plan.kind, drawn)
    if (plan.kind === Kind.BUTTON || plan.kind === Kind.INPUT) {
      panel.enabled = !drawn.disabled
      if (node.initialFocus && menu) menu.initial = panel
    }

    // Each kind that shows content of its own.
    switch (plan.kind) {
      case Kind.LABEL:
        this.parts.clocks.render(panel, node, drawn.clock)
        break
      case Kind.IMAGE:
        panel.SetImage(this.parts.loader.image(mod, node.image ?? ''))
        break
      case Kind.INPUT:
        this.showInput(mod, node, plan.id, drawn, kept)
        break
      case Kind.DOCUMENT_INPUT:
        if (!node.documentInput) break
        drawn.form = this.parts.documents.form(
          panel,
          mod,
          plan.id,
          node.documentInput,
          !!node.disabled,
          kept?.form,
          (form) =>
            this.host.current(mod, plan.id, panel)?.form === form &&
            this.host.accepts(menu),
        )
        break
      case Kind.DOCUMENT_OUTPUT: {
        // Writing the text again would drop the player's selection.
        const text = node.documentText ?? ''
        if (panel.text !== text) panel.text = text
      }
    }
  }

  /** showInput shows the mod's value in an input's control. */
  private showInput(
    mod: string,
    node: Node,
    id: string,
    drawn: Drawn,
    kept: Drawn | undefined,
  ): void {
    const { panel, style } = drawn
    if (node.input?.case === 'range') {
      if (drawn.range) drawn.range.draw(node.input.value, drawn.disabled)
      else drawn.range = this.rangeControl(mod, id, node.input.value, drawn)
    } else if (drawn.control && kept?.value !== drawn.value) {
      this.parts.inputs.answer(panel, node, drawn.slider, kept?.slider)
    }
    if (
      drawn.control === 'textEntry' &&
      (!kept ||
        kept.style.color !== style.color ||
        kept.style.fontSize !== style.fontSize)
    ) {
      this.parts.inputs.dressPlaceholder(panel, style)
    }
  }

  /**
   * drawChildren draws each of a node's children once, in order; a child seen
   * before would make a cycle. A layout's panels come from its file and a
   * document's from the drawing, not from the tree.
   */
  private drawChildren(pass: Pass, node: Node, plan: Plan, drawn: Drawn): void {
    // A menu's children hang from its content and open with it, and a root's
    // hang from the panel of its last sheet.
    const { panel, nested } = drawn
    const menu =
      plan.kind === Kind.MENU && node.menu && !drawn.menu
        ? this.parts.menus.mount(
            pass.mod,
            pass.run,
            plan.id,
            panel,
            node.menu,
            drawn.style.flowChildren ?? 'none',
          )
        : undefined
    if (menu) menu.dismiss = () => this.parts.documents.dismiss(menu.content)
    if (
      plan.kind === Kind.LAYOUT ||
      plan.kind === Kind.DOCUMENT_INPUT ||
      plan.kind === Kind.DOCUMENT_OUTPUT
    ) {
      return
    }

    // Move each child's panel behind the one before it.
    const parent = menu?.content ?? nested[nested.length - 1] ?? panel
    const place = { parent, flow: node.style?.flow, menu: menu ?? drawn.menu }
    let last: Panel | undefined
    for (const id of node.children ?? []) {
      const child = pass.nodes.get(id)
      if (!child || id === '' || pass.drawn.has(id)) continue
      const next = this.draw(pass, child, place)
      const first = parent.GetChild(0)
      if (last) parent.MoveChildAfter(next, last)
      else if (first && first !== next) parent.MoveChildBefore(next, first)
      last = next
    }
  }

  /**
   * rangeControl builds a range input's control on its new panel. It reports
   * each hold while the drawing still shows the control on that panel, and
   * the player's input is its while no stock overlay holds it and its menu,
   * if any, is open.
   */
  private rangeControl(
    mod: string,
    id: string,
    range: Range,
    { panel, disabled, menu }: Drawn,
  ): RangeControl {
    const control: RangeControl = new RangeControl(
      this.parts.panorama,
      panel,
      range,
      disabled,
      {
        send: (event) =>
          this.host.change?.(mod, id, { case: 'range', value: event }),
        live: () => this.host.current(mod, id, panel)?.range === control,
        open: () => !this.host.stock() && this.host.accepts(menu),
      },
    )
    return control
  }

  /**
   * bindLayout binds the named panels of the layout loaded in a node's panel.
   * A bound press counts only while the drawing shows that panel in an open
   * menu.
   */
  private bindLayout(mod: string, node: Node, panel: Panel): LayoutBindings {
    const id = node.id ?? ''
    return new LayoutBindings(
      this.parts.panorama,
      panel,
      `${mod} ${node.layout ?? ''}`,
      {
        text: (bound, token, variables) =>
          this.parts.clocks.localize(bound, token, variables),
        style: (style) => styleOf(style, false, undefined),
        image: (image) => this.parts.loader.image(mod, image),
        attempt: (what, fn) => this.parts.painter.attempt(what, fn),
      },
      (name) => {
        const drawn = this.host.current(mod, id, panel)
        if (drawn && this.host.accepts(drawn.menu)) {
          this.host.act(mod, id, name)
        }
      },
    )
  }

  /**
   * leave deletes the panel of a node that left the tree, once it has eased
   * to its exit style; it takes the pointer no more meanwhile.
   */
  private leave(drawn: Drawn): void {
    // A node without an exit style goes at once.
    if (Object.keys(drawn.exit).length === 0 || !drawn.exitSeconds) {
      this.delete(drawn)
      return
    }

    // Ease out, then go.
    drawn.over = false
    drawn.focused = false
    drawn.phase = drawn.exit
    this.parts.painter.paint(drawn)
    drawn.panel.hittest = false
    this.delete(drawn, drawn.exitSeconds)
  }

  /** delete deletes a node's panel after seconds, and its tooltip now. */
  private delete(drawn: Drawn, seconds = 0): void {
    this.parts.painter.untip(drawn)
    drawn.panel.DeleteAsync(seconds)
    this.parts.loader.deleted([drawn])
  }

  /**
   * timed returns the look the mod's timelines give the nodes of measure
   * over a node's style, keeping, as a hover does, only the properties the
   * panel can lift again.
   */
  private timed(
    mod: string,
    measure: string,
    style: Record<string, string>,
    parentFlow: Flow | undefined,
  ): TimedLook {
    const look = this.parts.timelines.look(mod, measure)
    return {
      style: layerOf(look?.style, style, parentFlow),
      classes: classNames(look?.classes ?? []),
    }
  }
}
