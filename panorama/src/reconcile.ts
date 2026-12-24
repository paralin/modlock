// The reconciler makes a mod's panels match its parts. It is the only file that
// creates, moves, styles or deletes a mod's panels. A panel stays while its
// part can still be drawn on it, so a transition animates a change; otherwise
// the part gets a new panel. Every way a panel leaves goes through dispose,
// in the order ../LayoutUnload.tla specifies.

import type { Node } from '../../src/wasm/ui/ui.pb.js'
import type { LayoutBindings } from './binding.js'
import { type Layers, layered, type Motion, still } from './motion.js'
import { attempt, type Panel, type Panorama } from './panel.js'
import { type Act, nativeEvents, type Part, type PanelEvent } from './parts.js'
import { restOf, type Styles } from './props.js'
import {
  layoutDataAttribute,
  layoutDataChanged,
  layoutModAttribute,
  layoutNodeAttribute,
  layoutUnloadingAttribute,
  routeAttribute,
} from './wire.js'

/** Tip is what a panel shows under the pointer. */
export type Tip =
  | { tip: 'text'; text: string }
  | { tip: 'item'; item: number }
  | { tip: 'ability'; ability: number; player: number }

/** Flags are the properties of a panel that a part may set outright. */
type Flags = Partial<Record<'hittest' | 'enabled' | 'visible', boolean>>

/** Held is one part's panel, and what the reconciler last did to it. */
export interface Held {
  readonly mod: string
  readonly panel: Panel
  /** up is the part whose panel holds this one, or null for a mod's root. */
  readonly up: Held | null
  readonly parent: Panel
  part: Part
  /** node is the mod's node the part draws, or null for a part of ours. */
  node: Node | null
  /** kids are the panels made in this one, in the order the game has them. */
  kids: Held[]
  /** layers are the part's, where Motions reads them. */
  readonly layers: Layers
  readonly motion: Motion
  /** heard holds the events the panel listens to. */
  readonly heard: Set<PanelEvent>
  /** flags, written and classes are what was last written to the panel. */
  readonly flags: Flags
  written: Styles
  classes: readonly string[]
  /** shown is the tooltip the panel shows, or null. */
  shown: Tip | null
  /** loaded, given and unloading follow the panel's layout and its data. */
  loaded: boolean
  given: string
  unloading: boolean
  bindings: LayoutBindings | null
  /** gone is true once the part left, though its panel may still ease out. */
  gone: boolean
}

/** Events hears each event on a part, unless the part left its panel. */
export type Events = (held: Held, act: Act, values: unknown[]) => boolean | void

/** Reconciler holds every mod's panels, by mod and then by part. */
export class Reconciler {
  private readonly mods = new Map<string, Map<string, Held>>()
  /** drawn holds the parts placed since the draw began. */
  private readonly drawn = new Set<Held>()
  /** earlier holds the mod's parts as they were when its draw began. */
  private earlier: ReadonlyMap<string, Held> = new Map()
  /** loads holds the layouts loaded since the draw began. */
  private readonly loads = new Set<Held>()
  /** changed records that a loaded layout has new data or routes to read. */
  private changed = false
  /** left records that a layout's panel was deleted. */
  private left = false

  constructor(
    private readonly panorama: Panorama,
    private readonly events: Events,
  ) {}

  /** all returns mod's parts, or every mod's. */
  *all(mod?: string): Generator<Held> {
    for (const [name, parts] of this.mods) {
      if (mod === undefined || mod === name) yield* parts.values()
    }
  }

  /** find returns the part with key in mod, if it is drawn. */
  find(mod: string, key: string): Held | undefined {
    return this.mods.get(mod)?.get(key)
  }

  /** lives reports whether held still draws its part on a panel the game has. */
  lives(held: Held): boolean {
    return !held.gone && held.panel.IsValid()
  }

  /**
   * place draws part under up, or under parent for a mod's root, and reports
   * whether its panel is new. The caller dresses it once its motion is known.
   */
  place(
    mod: string,
    part: Part,
    node: Node | null,
    up: Held | null,
    parent: Panel = up!.panel,
  ): [held: Held, fresh: boolean] {
    // Keep the panel, or dispose of it and all it holds, and make another.
    const old = this.find(mod, part.key)
    const kept = old && this.keeps(old, part, parent) ? old : undefined
    if (old && !kept) this.dispose([old], 'delete')
    const held = kept ?? this.make(mod, part, up, parent)
    const was = kept?.part
    held.part = part
    held.node = node
    this.drawn.add(held)

    // Keep the mod's parts in the order they were last drawn.
    const parts = this.mods.get(mod)!
    parts.delete(part.key)
    parts.set(part.key, held)

    // Listen to each event once; what it means is read as it fires.
    for (const event of Object.keys(part.on) as PanelEvent[]) {
      if (held.heard.has(event)) continue
      held.heard.add(event)
      this.listen(held, event)
    }

    // Write what differs from the last draw.
    if (part.takesFocus && !was?.takesFocus) held.panel.SetAcceptsFocus?.(true)
    for (const name of ['hittest', 'enabled', 'visible'] as const) {
      this.flag(held, name, part[name])
    }
    const { content } = part
    if (content.case === 'text' && held.panel.text !== content.text) {
      held.panel.text = content.text
    }
    if (content.case === 'image') {
      const shown = was?.content.case === 'image' && was.content.path
      if (shown !== content.path) held.panel.SetImage(content.path)
    }
    return [held, !kept]
  }

  /**
   * placeOwn draws the renderer's own parts under up, in order after the
   * node's children there, and deletes any it drew there before that parts
   * leaves out.
   */
  placeOwn(up: Held, parts: readonly Part[]): Held[] {
    // Place them, drop the ones left out, then put them after the nodes.
    const placed = parts.map((part) => {
      const [held] = this.place(up.mod, part, null, up)
      this.load(held)
      this.dress(held)
      return held
    })
    const dropped = up.kids.filter(
      (kid) => !kid.gone && !kid.node && !placed.includes(kid),
    )
    if (dropped.length !== 0) this.dispose(dropped, 'delete')
    const nodes = up.kids.filter((kid) => !kid.gone && kid.node)
    this.arrange(up, [...nodes, ...placed])
    return placed
  }

  /**
   * arrange puts live in order at the front of up's panel, followed by the
   * panels that are leaving it, which keep their order. It moves a panel only
   * where the order the game has differs.
   */
  arrange(up: Held, live: readonly Held[]): void {
    const order = up.kids.filter((kid) => kid.panel.IsValid())
    const wanted = [...live, ...order.filter((kid) => !live.includes(kid))]
    for (const [at, held] of live.entries()) {
      const there = order[at]
      if (!there || there === held) continue

      // Where only the panel here is out of place, move it to its own place.
      const before = wanted[wanted.indexOf(there) - 1]
      if (before && order[at + 1] === held) {
        up.panel.MoveChildAfter(there.panel, before.panel)
        order.splice(at, 1)
        order.splice(order.indexOf(before) + 1, 0, there)
        continue
      }

      // Otherwise bring the one that belongs here.
      up.panel.MoveChildBefore(held.panel, there.panel)
      order.splice(order.indexOf(held), 1)
      order.splice(at, 0, held)
    }
    up.kids = order
  }

  /** begin starts mod's draw, which sweep ends. */
  begin(mod: string): void {
    this.earlier = new Map(this.mods.get(mod))
    this.drawn.clear()
    this.loads.clear()
  }

  /** before returns the part that had key when the mod's draw began. */
  before(key: string): Held | undefined {
    return this.earlier.get(key)
  }

  /** sweep ends mod's draw: each part it did not place plays its exit. */
  sweep(mod: string): void {
    // A part whose parent also leaves goes with it.
    const gone = [...this.all(mod)].filter((held) => !this.drawn.has(held))
    this.dispose(
      gone.filter((held) => !held.up || this.drawn.has(held.up)),
      'exit',
    )
  }

  /** clear deletes every panel of mod, as it leaves or starts anew. */
  clear(mods: readonly string[]): void {
    const roots = mods.flatMap((mod) =>
      [...this.all(mod)].filter((held) => !held.up),
    )
    this.dispose(roots, 'delete')
  }

  /** release says goodbye to every layout and tooltip, and keeps the panels. */
  release(): void {
    this.dispose(
      [...this.all()].filter((held) => !held.up),
      'keep',
    )
  }

  /**
   * dispose lets go of tops and every part in them: their layouts hear that
   * they are unloading while their panels still live, then their tooltips go.
   * The panels of tops are then deleted, ease out first, or stay.
   */
  private dispose(tops: readonly Held[], how: 'delete' | 'exit' | 'keep') {
    // Tell the layouts, before anything can invalidate their panels.
    const all = tops.flatMap((held) => [...this.tree(held)])
    this.notify(all)

    // Drop their tooltips, and forget the parts whose panels go.
    for (const held of all) {
      this.tip(held, null)
      if (how === 'keep') continue
      held.gone = true
      this.left ||= held.part.content.case === 'layout' && isLinked(held.part)
      this.mods.get(held.mod)?.delete(held.part.key)
      this.drawn.delete(held)
    }
    if (how === 'keep') return

    // Delete the topmost panels, which take the rest with them.
    for (const held of tops) {
      if (!held.panel.IsValid()) continue
      const { exit = {}, exitSeconds = 0 } = held.layers
      const eases =
        how === 'exit' && exitSeconds > 0 && Object.keys(exit).length !== 0
      if (eases) {
        // It eases to its exit style and takes the pointer no more.
        Object.assign(held.motion, { over: false, focused: false, phase: exit })
        this.paint(held)
        held.panel.hittest = false
      }
      held.panel.DeleteAsync(eases ? exitSeconds : 0)
    }
  }

  /** tree returns held and every part in it that has not left before. */
  private *tree(held: Held): Generator<Held> {
    if (held.gone) return
    yield held
    for (const kid of held.kids) yield* this.tree(kid)
  }

  /** notify wakes each loaded layout among parts once, to unload. */
  private notify(parts: readonly Held[]): void {
    const loaded = parts.filter(
      (held) =>
        held.loaded &&
        !held.unloading &&
        held.part.content.case === 'layout' &&
        held.panel.IsValid(),
    )
    for (const held of loaded) {
      held.unloading = true
      held.panel.SetAttributeString(layoutUnloadingAttribute, '1')
    }
    if (loaded.length !== 0) this.wake()
  }

  /** wake makes every layout read its attributes again. */
  private wake(): void {
    this.panorama.DispatchEvent('PlaySoundEffect', layoutDataChanged)
  }

  /**
   * load loads the layout or sheet of a part whose panel lacks it, with the
   * mod's routes, or hands a loaded layout its new data. A layout whose addon
   * has not mounted yet loads on a later draw.
   */
  load(held: Held, routes: ReadonlyMap<string, string> = new Map()): void {
    // A sheet is a layout of its own that only names the sheet. It loads once.
    const { mod, panel, part } = held
    const { content } = part
    if (content.case === 'sheet') {
      if (held.loaded) return
      held.loaded = true
      if (panel.BLoadLayout(content.url, false, false)) return
      this.panorama.Msg(
        `[Modlock] ${mod} style sheet ${content.path} is unavailable`,
      )
      return
    }
    if (content.case !== 'layout' || content.url === null) return

    // Name the mod and the node, and hand over the data and routes, before the
    // layout's script can read them.
    if (!held.loaded) {
      panel.SetAttributeString(layoutModAttribute, mod)
      panel.SetAttributeString(layoutNodeAttribute, part.key)
      panel.SetAttributeString(layoutDataAttribute, content.data)
      for (const [name, value] of routes) {
        panel.SetAttributeString(routeAttribute(name), value)
      }
      held.loaded = panel.BLoadLayout(content.url, false, false)
      this.loads.add(held)
      if (!held.loaded) {
        this.panorama.Msg(
          `[Modlock] ${mod} layout ${content.path} is unavailable`,
        )
      }
    } else if (content.data !== held.given) {
      panel.SetAttributeString(layoutDataAttribute, content.data)
      this.changed = true
    }
    held.given = content.data
  }

  /** route hands changed routes to each layout that did not load with them. */
  route(mod: string, routes: ReadonlyMap<string, string>): void {
    if (routes.size === 0) return
    for (const held of this.all(mod)) {
      const reads = held.part.content.case === 'layout' && held.loaded
      if (!reads || !this.drawn.has(held) || this.loads.has(held)) continue
      for (const [name, value] of routes) {
        held.panel.SetAttributeString(routeAttribute(name), value)
      }
      this.changed = true
    }
  }

  /**
   * finish ends a screen's draw: it wakes the layouts if one has something new
   * to read, and reports whether a layout left since the last screen.
   */
  finish(): boolean {
    // Clear both marks for the next screen.
    if (this.changed) this.wake()
    const left = this.left
    this.changed = false
    this.left = false
    return left
  }

  /** dress makes held's classes and style match its part and its motion. */
  dress(held: Held): void {
    // Classes change one by one, so a sheet's transitions run.
    const { panel, motion } = held
    const had = held.classes
    held.classes = [...new Set([...held.part.classes, ...motion.timed.classes])]
    for (const name of had) {
      if (!held.classes.includes(name)) panel.RemoveClass(name)
    }
    for (const name of held.classes) {
      if (!had.includes(name)) panel.AddClass(name)
    }
    this.paint(held)
  }

  /**
   * paint writes each property of the style held should wear now that differs
   * from what it wears, returning the ones it dropped to their resting value.
   */
  paint(held: Held): void {
    const wants = layered(held.layers, held.motion)
    for (const name of Object.keys(held.written)) {
      const rest = name in wants ? undefined : restOf(name)
      if (rest !== undefined) this.write(held.panel, name, rest)
    }
    for (const [name, value] of Object.entries(wants)) {
      if (held.written[name] !== value) this.write(held.panel, name, value)
    }
    held.written = wants
  }

  /** write sets one style property; a refused one leaves the rest drawn. */
  write(panel: Panel, name: string, value: string): void {
    attempt(this.panorama, `set the style ${name}`, () => {
      panel.style[name] = value
    })
  }

  /**
   * show shows or hides a node's panel. A menu owns whether its panel shows,
   * so its first write goes to the panel even when that draws so already, and
   * no sheet can change it later.
   */
  show(held: Held, visible: boolean, owns = false): void {
    // Write only a change, but for the first write of a menu.
    const { panel, flags } = held
    const first = owns && flags.visible === undefined
    if (!first && panel.visible === visible) return
    if (owns) flags.visible = visible
    panel.visible = visible
  }

  /** tip shows tip on held's panel in place of the one it shows, or none. */
  tip(held: Held, tip: Tip | null): void {
    // Hide what shows, unless the game took it with the panel.
    const { panel, shown } = held
    held.shown = tip
    if (shown && panel.IsValid()) {
      const hide = {
        text: 'UIHideTextTooltip',
        item: 'CitadelHideModHoverTooltip',
        ability: 'CitadelHideAbilityDetailsTooltip',
      }[shown.tip]
      this.panorama.DispatchEvent(hide, panel)
    }

    // Show the new one. An item card's second value is the game's default, as
    // its own shop hover sends.
    switch (tip?.tip) {
      case 'text':
        this.panorama.DispatchEvent('UIShowTextTooltip', panel, tip.text)
        break
      case 'item':
        this.panorama.DispatchEvent(
          'CitadelShowModHoverTooltip',
          panel,
          tip.item,
          0,
        )
        break
      case 'ability':
        this.panorama.DispatchEvent(
          'CitadelShowAbilityDetailsTooltip',
          panel,
          tip.ability,
          tip.player,
        )
    }
  }

  /**
   * keeps reports whether part can stay on held's panel: what the panel was
   * made from, its place and its layout stay, and each property that part
   * drops has a resting value to return to.
   */
  private keeps(held: Held, part: Part, parent: Panel): boolean {
    const wants = layered(part.layers, held.motion)
    return (
      held.panel.IsValid() &&
      held.panel.paneltype === part.type &&
      held.part.identity === part.identity &&
      held.parent === parent &&
      !held.unloading &&
      Object.keys(held.written).every(
        (name) => name in wants || restOf(name) !== undefined,
      )
    )
  }

  /** make creates part's panel in parent, after the panels already there. */
  private make(mod: string, part: Part, up: Held | null, parent: Panel): Held {
    // The game refuses an undefined properties argument.
    const panel = part.made
      ? this.panorama.CreatePanel(part.type, parent, part.name, part.made)
      : this.panorama.CreatePanel(part.type, parent, part.name)
    if (part.content.case === 'option') {
      attempt(this.panorama, 'add an option', () => parent.AddOption(panel))
    }

    // Hold it under its mod and its parent.
    const held: Held = {
      mod,
      panel,
      up,
      parent,
      part,
      node: null,
      kids: [],
      get layers() {
        return this.part.layers
      },
      motion: still(),
      heard: new Set(),
      flags: {},
      written: {},
      classes: [],
      shown: null,
      loaded: false,
      given: '',
      unloading: false,
      bindings: null,
      gone: false,
    }
    up?.kids.push(held)
    let parts = this.mods.get(mod)
    if (!parts) {
      parts = new Map<string, Held>()
      this.mods.set(mod, parts)
    }
    parts.set(part.key, held)
    return held
  }

  /**
   * listen passes event on held's panel to the drawing while held lives. The
   * game reads a native handler's false as the event left to others.
   */
  private listen(held: Held, event: PanelEvent): void {
    const native = (nativeEvents as readonly string[]).includes(event)
    const hear = (...values: unknown[]): boolean | void => {
      const act = held.part.on[event]
      if (act && this.lives(held)) return this.events(held, act, values)
      if (native) return false
    }
    if (native) {
      this.panorama.RegisterEventHandler?.(event, held.panel, hear)
    } else {
      held.panel.SetPanelEvent(event, hear)
    }
  }

  /** flag sets one of the panel's flags, unless it is unset or stands. */
  private flag(
    held: Held,
    name: keyof Flags,
    value: boolean | undefined,
  ): void {
    if (value === undefined || held.flags[name] === value) return
    held.flags[name] = value
    held.panel[name] = value
  }
}

/** isLinked reports whether a layout's part has a file to load. */
function isLinked({ content }: Part): boolean {
  return content.case === 'layout' && content.url !== null
}
