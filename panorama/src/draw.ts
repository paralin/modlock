// Drawing turns each mod's tree into stock panels. It runs no mod code: parts.ts
// describes each node from its typed fields, reconcile.ts makes the panels
// match, and the machines, such as an input's or a menu's, hold what the
// player is doing between draws. Drawing passes each event on a panel to the
// machine it belongs to, and draws again what the machine changed.
//
// A layout node is the one exception to stock panels: a host that has reviewed
// a mod's content addon passes Layouts, and the drawing loads the mod's layout
// into the node's panel. The same hosts load the mod's style sheets. The
// drawing reaches the game only through the Panorama it is given, so a host's
// own interface script may draw the screens it receives another way.

import {
  type Flow,
  Frame,
  Kind,
  type Node,
  type Screen,
  type Timeline,
  type Tree,
} from '../../src/wasm/ui/ui.pb.js'
import { Agenda, wallTime } from './agenda.js'
import { LayoutBindings } from './binding.js'
import {
  placeholderStyle,
  readControl,
  showControl,
  showPlaceholder,
  valueOf,
} from './controls.js'
import { Documents, type Form } from './document.js'
import {
  isAddonName,
  isClassName,
  isLayoutPath,
  isRouteName,
  isSheetPath,
  isSoundEvent,
} from './gen/names.js'
import type { InputValue, Report } from './gen/reports.js'
import { Input } from './inputs.js'
import { Labels } from './labels.js'
import { type Expanded, Lists, type Window } from './list.js'
import { type MenuHost, Menus, type Surface } from './menu.js'
import { type Look, Motions, plain } from './motion.js'
import { CHAT_OPEN, findChatBox } from './overlay.js'
import {
  attempt,
  layoutSize,
  type Panel,
  type Panorama,
  pointerShare,
} from './panel.js'
import {
  type Act,
  describe,
  describeForm,
  describeMenu,
  describeOptions,
  describeRange,
  describeSheet,
  type Links,
} from './parts.js'
import { type Measured, measurePlacement } from './placement.js'
import { overlayOf } from './props.js'
import { RangeHold, sameTrack } from './range.js'
import { type Held, Reconciler, type Tip } from './reconcile.js'
import { Sounds } from './sounds.js'
import { Timelines } from './timeline.js'
import { Voices } from './voice.js'

// A host's own interface script reads the names of the protocol from here.
export { isLayoutPath, isRouteName, isSheetPath } from './gen/names.js'
export {
  type InputValue,
  maxActionPayload,
  writeAction as actionCommand,
  writeInput as inputCommand,
  writePress as pressCommand,
  writeWindow as windowCommand,
} from './gen/reports.js'
export { clockText } from './labels.js'
export { CHAT_OPEN } from './overlay.js'
export type { Box, Panel, Panorama } from './panel.js'
export type { Measured } from './placement.js'
export {
  layoutDataAttribute,
  layoutDataChanged,
  layoutModAttribute,
  layoutNodeAttribute,
  layoutUnloadingAttribute,
  routeAttribute,
} from './wire.js'

/** addonLayout is the URL of the layout at path in addon. */
export function addonLayout(addon: string, path: string): string {
  return `file://{resources}/layout/${addon}/${path}`
}

/**
 * sheetLayout is the path of the layout the build writes beside the sheet at
 * path, which includes the sheet and nothing else.
 */
export function sheetLayout(path: string): string {
  return `${path}.xml`
}

/**
 * Press reports a press on a mod's button, or, with action, on the panel of
 * the layout node that a binding names action.
 */
export type Press = (mod: string, node: string, action?: string) => void

/** Change reports a change the player made to a mod's input. */
export type Change = (mod: string, node: string, value: InputValue) => void

/** DrawingReport is every kind of report a drawing makes. */
export type DrawingReport = Extract<
  Report,
  { case: 'press' | 'action' | 'input' | 'window' }
>

/**
 * Layouts lets a host load the layouts of mods whose content it has reviewed.
 * A layout's script runs in the player's game, so only a host that checked
 * the mod's addon passes one.
 */
export interface Layouts {
  /**
   * url returns the URL of mod's layout at path, a path isLayoutPath accepts,
   * or null when the host does not load that mod's layouts.
   */
  url(mod: string, path: string): string | null
  /**
   * addon returns the name of the content addon that holds mod's files, which
   * an image names as {addon}, or null when the host does not know it.
   */
  addon(mod: string): string | null
  /**
   * unloaded runs after the drawing deletes one or more layouts' panels. A
   * layout's key binds replaced the host's for the whole game process, so the
   * host binds its keys again.
   */
  unloaded(): void
}

/**
 * AddonLayouts loads each mod's layouts from the content addon its tree names,
 * the one a Modlock session mounted: follow it to each screen before drawing
 * the screen. A mod whose tree names no addon has no layouts to load.
 */
export class AddonLayouts implements Layouts {
  /** addons holds the content addon each mod's tree last named, by mod. */
  private readonly addons = new Map<string, string>()

  /** follow records the addon each of screen's trees names. */
  follow(screen: Screen | null): void {
    for (const tree of screen?.trees ?? []) {
      this.addons.set(tree.mod ?? '', tree.addon ?? '')
    }
  }

  url(mod: string, path: string): string | null {
    const addon = this.addon(mod)
    return addon ? addonLayout(addon, path) : null
  }

  addon(mod: string): string | null {
    return this.addons.get(mod) || null
  }

  unloaded(): void {}
}

/** Mod is one mod's interface between draws. */
interface Mod {
  readonly generation: bigint
  readonly frame: Frame
  readonly overShop: boolean
  readonly followsPlacement: boolean
  /** addon is the content addon the tree names, or ''. */
  readonly addon: string
  /** routes holds the value of each route the mod sends. */
  readonly routes: ReadonlyMap<string, string>
  timelines: { generation: bigint; runs: Timelines } | undefined
}

/** Draw is what the nodes of one mod's tree share while it is drawn. */
interface Draw {
  readonly mod: string
  readonly nodes: ReadonlyMap<string, Node>
  readonly region: Tree['region']
  readonly routes: ReadonlyMap<string, string>
  readonly rows: Expanded
  readonly links: Links
  /** seen holds the nodes drawn so far; a node seen twice would be a cycle. */
  readonly seen: Set<string>
}

/** DragCallbacks is what Panorama's DragStart hands its handler. */
interface DragCallbacks {
  /** displayPanel is the panel the drag carries under the pointer. */
  displayPanel: Panel | null
  offsetX: number
  offsetY: number
}

/** gateTick is how often the chat box and the voice marks are read, in seconds. */
const gateTick = 0.1

/** addonPlace is the place in an image's path that names the mod's addon. */
const addonPlace = '{addon}'

/** nobody is the names heard where no node follows a voice. */
const nobody: ReadonlySet<string> = new Set()

/** Drawing keeps the panels of every mod's tree under one parent. */
export class Drawing {
  private readonly mods = new Map<string, Mod>()
  private readonly agenda: Agenda<unknown>
  private readonly panels: Reconciler
  private readonly motions: Motions<Held>
  private readonly labels: Labels
  private readonly lists: Lists
  private readonly sounds: Sounds
  private readonly menus: Menus
  private readonly documents: Documents

  /** inputs, ranges, forms and surfaces hold the machine each panel drives. */
  private readonly inputs = new WeakMap<Held, Input>()
  private readonly ranges = new WeakMap<Held, RangeHold>()
  private readonly forms = new WeakMap<Held, Form>()
  private readonly surfaces = new WeakMap<Held, Surface>()
  /** contents holds each menu's content, which can outlast the menu's node. */
  private readonly contents = new WeakMap<Surface, Held>()

  /** last is the screen last drawn, which a scrolled list draws again. */
  private last: Screen | null = null
  /** hud is the panel that fills the HUD's frame, once a mod asks for it. */
  private hud: Panel | null = null
  /** overHud is the HUD frame inside overShop when a separate layer is given. */
  private overHud: Panel | null = null
  /** gated holds the parts that hide in chat or show while a player speaks. */
  private gated: Held[] = []
  private chatBox: Panel | null = null
  private voices: Voices | null = null
  /** refused holds the files logged as having no content to load. */
  private readonly refused = new Set<string>()

  constructor(
    private readonly panorama: Panorama,
    private readonly parent: Panel,
    private readonly press: Press,
    private readonly layouts?: Layouts,
    private readonly change?: Change,
    private readonly menuHost?: MenuHost,
    window?: Window,
    private readonly overShop?: Panel,
  ) {
    // Every part that waits for time shares one agenda.
    const schedule = panorama.Schedule?.bind(panorama)
    this.agenda = new Agenda(schedule)
    this.panels = new Reconciler(panorama, (held, act, values) =>
      this.act(held, act, values),
    )
    this.motions = new Motions(this.agenda, (held) => {
      if (this.panels.lives(held)) this.panels.paint(held)
    })
    this.labels = new Labels(panorama, this.agenda)
    this.lists = new Lists(window)
    this.sounds = new Sounds(panorama, schedule)

    // Menus and documents reach their panels through these.
    this.menus = new Menus(
      this.agenda,
      {
        live: (surface) => this.menuOf(surface)?.panel.IsValid() ?? false,
        show: (surface) => this.showMenu(surface),
        focus: (surface) => this.focusMenu(surface),
        blur: (surface) => this.blurMenu(surface),
      },
      menuHost,
    )
    this.documents = new Documents(this.agenda, (line) => {
      panorama.DispatchEvent('CitadelConCommand', line)
    })
  }

  /** scoreboard takes the game's scoreboard action, including key-up. */
  scoreboard(pressed: boolean): void {
    this.menus.scoreboard(pressed)
  }

  /**
   * release lets go of what outlasts the panels, as the player leaves: the
   * menu's cursor, a document on its way, the layouts' scripts, the game's
   * tooltips and the sounds the mods' cues started.
   */
  release(): void {
    // Drop the player's input before a departing layout hears of it.
    this.menus.close()
    this.documents.cancel()
    this.panels.release()
    this.sounds.release()
  }

  /** draw makes the panels match screen, keeping each panel whose node stays. */
  draw(screen: Screen | null): void {
    // Let go of the mods the screen no longer holds.
    this.last = screen
    const trees = new Map(
      (screen?.trees ?? []).map((tree) => [tree.mod ?? '', tree]),
    )
    const dropped = [...this.mods].filter(([mod]) => !trees.has(mod))
    this.panels.clear(dropped.map(([mod]) => mod))
    for (const [mod, { timelines }] of dropped) {
      this.mods.delete(mod)
      timelines?.runs.release()
      this.lists.drop(mod)
      this.sounds.drop(mod)
    }

    // Draw each mod's tree.
    for (const [mod, tree] of trees) {
      this.drawTree(mod, tree, screen?.paused ?? false)
    }
    this.labels.prune()

    // Tell the layouts to read again, and let the host bind its keys again
    // once layouts are gone.
    if (this.panels.finish()) this.layouts?.unloaded()

    // Bind each layout's panels now that its script has read the new data, and
    // show the nodes that follow the chat box or a voice.
    const parts = [...this.panels.all()]
    for (const held of parts) held.bindings?.settle()
    this.gated = parts.filter(({ node }) => isGated(node))
    if (this.gate()) {
      this.agenda.repeat('gate', gateTick, () => this.gate())
    }
    this.menus.finish()
    this.documents.check()
  }

  /**
   * placement reads where the screen laid out each mod whose root follows
   * placement, in layout units from the screen's top left. It reads nothing
   * until the game has laid out the screen and the HUD frame.
   */
  placement(): Map<string, Measured> {
    // The HUD's frame is made only once a mod follows placement.
    const following = [...this.mods].flatMap(([mod, { followsPlacement }]) =>
      followsPlacement ? [mod] : [],
    )
    const measured = new Map<string, Measured>()
    if (following.length === 0 || !(layoutSize(this.parent)[0] > 0)) {
      return measured
    }

    // Of two nodes with one name, the first drawn counts.
    const hud = this.hudFrame()
    for (const mod of following) {
      const boxes = [...this.panels.all(mod)].flatMap(
        ({ node, panel }): [string, Panel][] =>
          node?.measure ? [[node.measure, panel]] : [],
      )
      const each = measurePlacement(this.parent, hud, boxes)
      if (each) measured.set(mod, each)
    }
    return measured
  }

  /** hudFrame returns the panel that fills the HUD's frame, making it once. */
  private hudFrame(over = false): Panel {
    // Reuse a valid frame, or create one under the over-shop layer when active.
    const base = over && this.overShop ? this.overShop : this.parent
    const useOver = base === this.overShop
    const existing = useOver ? this.overHud : this.hud
    if (existing?.IsValid()) return existing
    const hud = this.panorama.CreatePanel('Panel', base, 'ModlockHud')
    if (useOver) this.overHud = hud
    else this.hud = hud

    // It passes clicks through and fills the screen. The game's HUD sheet sizes
    // its clamp_width, so the frame narrows to the middle 1920 layout units
    // when the player keeps a wide screen's HUD there.
    hud.hittest = false
    hud.AddClass('clamp_width')
    hud.style.width = '100%'
    hud.style.height = '100%'
    hud.style.horizontalAlign = 'center'
    return hud
  }

  /** drawTree draws one mod's nodes from its root down, in its region. */
  private drawTree(mod: string, tree: Tree, paused: boolean): void {
    // Read the nodes, with each list drawn as the rows it shows, and the
    // mod's routes.
    const nodes = new Map(
      (tree.nodes ?? []).map((node) => [node.id ?? '', node]),
    )
    const rows = this.lists.expand(mod, nodes)
    const routes = new Map(
      [...nodes.values()].flatMap(({ kind, route = '', data = '' }) =>
        kind === Kind.ROUTE && isRouteName(route) ? [[route, data]] : [],
      ),
    )

    // A new generation replaces every panel and its script's state, even when
    // a clear and a redraw share one screen. So does a new frame, whose root
    // hangs from another panel.
    const old = this.mods.get(mod)
    const root = nodes.get('') ?? {}
    const state: Mod = {
      generation: tree.generation ?? 0n,
      frame: root.frame ?? Frame.SCREEN,
      overShop: !!root.overShop,
      followsPlacement: !!root.followsPlacement,
      addon: tree.addon ?? '',
      routes,
      timelines: old?.timelines,
    }
    this.mods.set(mod, state)
    if (
      old &&
      (old.generation !== state.generation ||
        old.frame !== state.frame ||
        old.overShop !== state.overShop)
    ) {
      this.panels.clear([mod])
    }

    // Draw the nodes, and read the height each list was laid out at.
    this.panels.begin(mod)
    const draw: Draw = {
      mod,
      nodes,
      region: tree.region,
      routes,
      rows,
      links: this.linksOf(mod),
      seen: new Set(),
    }
    const base = state.overShop && this.overShop ? this.overShop : this.parent
    const parent =
      state.frame === Frame.HUD ? this.hudFrame(state.overShop) : base
    this.drawNode(draw, '', root, null, parent, undefined)
    this.measureLists(draw)

    // Hand the layouts drawn before the routes that changed, an empty value
    // for one the mod no longer sends, and let the nodes left out leave.
    const names = new Set([...(old?.routes.keys() ?? []), ...routes.keys()])
    const changed = [...names].filter(
      (name) => old?.routes.get(name) !== routes.get(name),
    )
    this.panels.route(
      mod,
      new Map(changed.map((name) => [name, routes.get(name) ?? ''])),
    )
    this.panels.sweep(mod)

    // Play what the mod timed.
    this.sounds.draw(mod, state.generation, root.cues ?? [])
    this.time(mod, state, root.timelines ?? [], paused)
  }

  /**
   * time runs a mod's timelines. The first screen joins each run at its end,
   * and a new lifetime clears the old one's looks and plays its own runs.
   */
  private time(
    mod: string,
    state: Mod,
    timelines: readonly Timeline[],
    paused: boolean,
  ): void {
    // Start a new lifetime's timelines.
    const { generation, timelines: old } = state
    if (old?.generation !== generation) {
      old?.runs.release()
      const host = {
        schedule: (seconds: number, run: () => void) =>
          this.panorama.Schedule?.(seconds, run),
        now: wallTime,
        look: (measure: string) => this.retime(mod, measure),
        play: (sound: string, seconds: number) =>
          this.sounds.play(mod, sound, seconds),
      }
      state.timelines = {
        generation,
        runs: new Timelines(host, old === undefined),
      }
    }

    // Follow the game's pause before the steps that wait on it.
    state.timelines?.runs.pause(paused)
    state.timelines?.runs.draw(timelines)
  }

  /** retime gives the nodes of measure the look mod's timelines now give. */
  private retime(mod: string, measure: string): void {
    for (const held of this.panels.all(mod)) {
      if (held.node?.measure !== measure || !held.panel.IsValid()) continue
      held.motion.timed = this.timedLook(held, flowAround(held.up))
      this.panels.dress(held)
    }
  }

  /** timedLook returns the look mod's timelines give the node held draws. */
  private timedLook(
    { mod, node, layers }: Pick<Held, 'mod' | 'node' | 'layers'>,
    flow: Flow | undefined,
  ): Look {
    const measure = node?.measure
    const look = measure
      ? this.mods.get(mod)?.timelines?.runs.look(measure)
      : undefined
    if (!look) return plain
    return {
      style: overlayOf(look.style, layers.own, { flow }),
      classes: look.classes.filter(isClassName),
    }
  }

  /**
   * drawNode draws node in up, or in parent for a root, then its children in
   * order. menu is the menu it is in, if any.
   */
  private drawNode(
    draw: Draw,
    id: string,
    node: Node,
    up: Held | null,
    parent: Panel,
    menu: Surface | undefined,
  ): Held {
    // Describe the node where it stands.
    const { mod, rows, links } = draw
    draw.seen.add(id)
    const flow = flowAround(up)
    const part = describe(
      mod,
      id,
      node,
      {
        root: id === '',
        flow,
        region: id === '' ? draw.region : undefined,
        scrolls: rows.lists.includes(id),
        rowOf: rows.rows.get(id),
      },
      links,
    )

    // Give the panel it has its timeline's look, which decides whether the
    // panel can stay.
    const before = this.panels.before(id)
    const was = before && { node: before.node, layers: before.layers }
    const timed = this.timedLook({ mod, node, layers: part.layers }, flow)
    if (before) before.motion.timed = timed

    // Keep that panel or make one. The pointer stays on a node through both.
    const [held, fresh] = this.panels.place(mod, part, node, up, parent)
    held.motion.timed = timed
    held.motion.over = before?.motion.over ?? false
    this.motions.draw(held, fresh, was?.layers.cycle?.key)
    if (!fresh && isGated(was?.node) && !isGated(node)) {
      held.panel.visible = true
    }

    // Fill it, then style it.
    this.fill(draw, held, fresh ? undefined : was)
    this.panels.dress(held)
    this.retip(held)
    const { initialFocus, kind } = node
    if (menu && initialFocus && (kind === Kind.BUTTON || kind === Kind.INPUT)) {
      menu.initial = id
    }

    // Draw the panels of its own kind, then its children in the innermost.
    const [holder, surface] = this.drawOwn(draw, held, menu)
    if (!holder) return held
    const kids: Held[] = []
    for (const child of node.children ?? []) {
      const next = draw.nodes.get(child)
      if (!next || child === '' || draw.seen.has(child)) continue
      kids.push(this.drawNode(draw, child, next, holder, holder.panel, surface))
    }
    this.panels.arrange(holder, kids)
    return held
  }

  /**
   * fill gives held's panel its content. was is what the panel drew before, or
   * undefined for a new panel.
   */
  private fill(
    draw: Draw,
    held: Held,
    was: Pick<Held, 'node' | 'layers'> | undefined,
  ): void {
    const { mod, panel, part, node } = held
    const { content } = part
    switch (content.case) {
      case 'label':
        this.labels.draw(held)
        break
      case 'layout':
        // A loaded layout binds its named panels.
        this.panels.load(held, draw.routes)
        if (!held.loaded) break
        held.bindings ??= new LayoutBindings(
          this.panorama,
          panel,
          `${mod} ${content.path}`,
          {
            localize: (...args) => this.labels.localize(...args),
            image: (path) => this.linksOf(mod).image(path),
            press: (name) => {
              if (this.accepts(held)) this.send(held, name)
            },
          },
        )
        held.bindings.draw(node?.bindings ?? [])
        break
      case 'sheet':
        this.panels.load(held)
        break
      case 'input':
        this.fillInput(held, node ?? {}, was)
    }
  }

  /** fillInput shows an input the mod's value, unless it is an echo. */
  private fillInput(
    held: Held,
    node: Node,
    was: Pick<Held, 'node' | 'layers'> | undefined,
  ): void {
    // A range draws its own handles.
    const { panel } = held
    const { input } = node
    if (!input?.case || input.case === 'range') return

    // Show a value the mod changed. New bounds place even an old one anew.
    const old = was?.node?.input
    const machine = this.inputs.get(held) ?? this.listenInput(held)
    if (!was || JSON.stringify(old?.value) !== JSON.stringify(input.value)) {
      const track = old?.case === 'slider' ? old.value : {}
      const moved = input.case === 'slider' && !sameTrack(input.value, track)
      machine.answer(valueOf(node), moved)
    }

    // Dress an entry's placeholder in the entry's own color and size.
    const { own } = held.layers
    const same =
      was?.layers.own.color === own.color &&
      was?.layers.own.fontSize === own.fontSize
    if (input.case !== 'textEntry' || (was && same)) return
    const placeholder = panel.FindChildTraverse('PlaceholderText')
    if (!placeholder) return
    for (const [name, value] of Object.entries(placeholderStyle(own))) {
      this.panels.write(placeholder, name, value)
    }
  }

  /** listenInput makes the machine that gathers held's edits. */
  private listenInput(held: Held): Input {
    // Text and a slider gather their edits; the rest report each one at once.
    const { mod, panel, part } = held
    const kind = held.node?.input?.case
    const machine = new Input(
      this.agenda,
      kind === 'textEntry' || kind === 'slider',
      {
        open: () => this.takesEdits(held),
        epoch: () => this.surfaceOf(held)?.epoch,
        read: () =>
          this.accepts(held)
            ? attempt(this.panorama, 'read an input', () =>
                readControl(panel, held.node ?? {}),
              )
            : undefined,
        show: () =>
          attempt(this.panorama, 'write an input', () =>
            showControl(panel, held.node ?? {}),
          ),
        send: (value) => {
          this.sound(held.node?.sound)
          this.change?.(mod, part.key, value)
        },
      },
    )
    this.inputs.set(held, machine)
    return machine
  }

  /**
   * drawOwn draws the panels the renderer adds to a node: a root's later
   * sheets, a menu's content and opener, a range's handles, a document's form
   * or a dropdown's options. It returns the part that holds the node's
   * children, or null for a node that takes none, and the menu they are in.
   */
  private drawOwn(
    draw: Draw,
    held: Held,
    menu: Surface | undefined,
  ): [holder: Held | null, menu: Surface | undefined] {
    // A layout's panels come from its file, and a document's are the form's.
    const { mod, part, node } = held
    const { key: id } = part
    const kind = id === '' ? Kind.PANEL : (node?.kind ?? Kind.PANEL)
    const flow = part.layers.own.flowChildren ?? 'none'
    if (kind === Kind.LAYOUT || kind === Kind.DOCUMENT_OUTPUT) {
      return [null, menu]
    }
    if (kind === Kind.DOCUMENT_INPUT) {
      this.drawForm(held)
      return [null, menu]
    }

    // Each later sheet of a root loads into a panel inside the one before.
    if (id === '') {
      let holder = held
      const sheets = draw.links.sheets(node?.sheets ?? []).slice(1)
      for (const [index, sheet] of sheets.entries()) {
        const part = describeSheet(id, index, sheet, flow)
        holder = this.panels.placeOwn(holder, [part])[0]!
      }
      return [holder, menu]
    }

    // A menu inside another is a plain panel of it.
    if (kind === Kind.MENU && node?.menu && !menu) {
      const old = this.surfaces.get(held)
      const surface = this.menus.mount(mod, id, node.menu, old)
      this.surfaces.set(held, surface)
      const content = this.showMenu(surface, held) ?? held
      this.contents.set(surface, content)
      return [content, surface]
    }

    // A range moves its handles, and a dropdown keeps its options.
    if (kind === Kind.INPUT && node?.input?.case === 'range') {
      this.drawRange(held, node.input.value, !!node.disabled)
    } else if (kind === Kind.INPUT && node?.input?.case === 'dropdown') {
      const options = node.input.value.options ?? []
      this.panels.placeOwn(held, describeOptions(id, options))
    }
    return [held, menu]
  }

  /** drawRange gives a range's machine the mod's range and shows its handles. */
  private drawRange(
    held: Held,
    range: ConstructorParameters<typeof RangeHold>[1],
    disabled: boolean,
  ): void {
    // Give the machine the new range, or make it with its panel.
    const { mod, panel, part } = held
    const old = this.ranges.get(held)
    old?.draw(range, disabled)
    if (!old) {
      const machine = new RangeHold(this.agenda, range, disabled, {
        live: () => this.panels.lives(held),
        open: () => !this.menuHost?.stock() && this.accepts(held),
        pointer: () => pointerShare(this.panorama, panel),
        changed: () => this.showRange(held),
        send: (value) => this.change?.(mod, part.key, { case: 'range', value }),
      })
      this.ranges.set(held, machine)
    }
    this.showRange(held)
  }

  /** showRange moves a range's handles to where its machine has them. */
  private showRange(held: Held): void {
    const range = this.ranges.get(held)
    if (!range || !this.panels.lives(held)) return
    this.panels.placeOwn(held, describeRange(held.part.key, range.view()))
  }

  /** drawForm gives a document's form the mod's settings and shows it. */
  private drawForm(held: Held): void {
    // Make the form with its panel, so a new panel starts a new draft.
    const { mod, part, node } = held
    const config = node?.documentInput
    if (!config) return
    let form = this.forms.get(held)
    if (!form) {
      const entry = () =>
        held.kids.find((kid) => kid.part.type === 'TextEntry')?.panel
      form = {
        mod,
        node: part.key,
        config,
        control: 0n,
        disabled: false,
        status: '',
        port: {
          open: () =>
            this.accepts(held) &&
            (this.menuHost?.allowed() ?? true) &&
            !this.menuHost?.stock(),
          text: () => entry()?.text ?? '',
          clear: () => {
            const panel = entry()
            if (panel) panel.text = ''
          },
          changed: () => this.showForm(held),
        },
      }
      this.forms.set(held, form)
    }

    // Take the settings, then show them.
    this.documents.draw(form, config, !!node.disabled)
    this.showForm(held)
  }

  /** showForm shows whether a form can send, and how its document fares. */
  private showForm(held: Held): void {
    // The label sits in the submit button, and the rest in the form.
    const form = this.forms.get(held)
    if (!form || !this.panels.lives(held)) return
    const parts = describeForm(held.part.key, this.documents.view(form))
    const own = [parts.entry, parts.submit, parts.status]
    const [, submit] = this.panels.placeOwn(held, own)
    this.panels.placeOwn(submit!, [parts.label])
  }

  /** menuOf returns the menu node's part that surface belongs to. */
  private menuOf(surface: Surface): Held | undefined {
    const held = this.panels.find(surface.mod, surface.id)
    return held && this.surfaces.get(held) === surface ? held : undefined
  }

  /** showMenu shows a menu's content or its opener, and returns its content. */
  private showMenu(
    surface: Surface,
    held = this.menuOf(surface),
  ): Held | undefined {
    // The opener stays available while the content is hidden.
    if (!held?.panel.IsValid()) return undefined
    const parts = describeMenu(held.part.key, {
      open: this.menus.isOpen(surface),
      label: held.node?.menu?.openLabel ?? '',
      flow: held.layers.own.flowChildren ?? 'none',
    })
    const own = [parts.content, parts.opener]
    const [content, opener] = this.panels.placeOwn(held, own)
    this.panels.placeOwn(opener!, [parts.label])
    const shown = !!parts.content.visible || !!parts.opener.visible
    this.panels.show(held, shown, true)
    return content
  }

  /** focusMenu gives the keyboard to the control a menu names, or its content. */
  private focusMenu(surface: Surface): void {
    const { mod, initial } = surface
    const named = initial === null ? undefined : this.panels.find(mod, initial)
    const target = named?.panel.IsValid() ? named : this.contents.get(surface)
    target?.panel.SetFocus?.()
  }

  /** blurMenu cancels a document in the menu and takes back its keyboard. */
  private blurMenu(surface: Surface): void {
    // The menu may have left the tree already, while its panel eases out.
    const content = this.contents.get(surface)
    if (!content) return
    this.documents.dismiss((form) => {
      const holds = (held: Held): boolean =>
        this.forms.get(held) === form || held.kids.some(holds)
      return holds(content)
    })

    // Return only the focus the menu owned.
    const { panel } = content
    if (
      panel.IsValid() &&
      (panel.BHasKeyFocus?.() || panel.BHasDescendantKeyFocus?.())
    ) {
      this.panorama.DispatchEvent('DropInputFocus', panel)
    }
  }

  /** surfaceOf returns the menu held is in, or belongs to, if any. */
  private surfaceOf(held: Held): Surface | undefined {
    for (let at = held.up; at; at = at.up) {
      const surface = this.surfaces.get(at)
      if (surface) return surface
    }
    return undefined
  }

  /** accepts reports whether held is drawn, and in an open menu if in any. */
  private accepts(held: Held): boolean {
    const surface = this.surfaceOf(held)
    return this.panels.lives(held) && (!surface || this.menus.accepts(surface))
  }

  /** takesEdits reports whether the player may change the input held draws. */
  private takesEdits(held: Held): boolean {
    return !held.node?.disabled && !!this.change && this.accepts(held)
  }

  /** act does what an event on held's panel means. */
  private act(held: Held, act: Act, values: unknown[]): boolean | void {
    const { mod, node, part, up } = held
    const { key: id } = part
    switch (act.act) {
      case 'press':
        return this.pressButton(held)
      case 'point':
        return this.point(held, act.over)

      // Edit an input.
      case 'edit':
        if (part.type === 'TextEntry') showPlaceholder(held.panel)
        return this.inputs.get(held)?.edit()
      case 'submit':
        return this.submit(held)
      case 'focus':
        return this.focus(held, act.on)
      case 'wheel':
        return this.wheel(held, act.steps)

      // Open and close a menu.
      case 'openMenu': {
        const surface = this.surfaceOf(held)
        if (surface && part.visible) this.menus.open(surface)
        return
      }
      case 'cancelMenu': {
        const surface = this.surfaceOf(held)
        return surface && this.menus.cancel(surface)
      }

      // Scroll a list and choose a row.
      case 'scrollList':
        return this.redraw(this.lists.step(mod, id, act.steps))
      case 'moveRow':
        this.redraw(this.lists.move(mod, id, act.rows))
        return
      case 'chooseRow':
        return this.chooseRow(mod, id, this.lists.focused(mod, id))
      case 'pressRow':
        this.chooseRow(mod, act.list, this.lists.focus(mod, act.list, id))
        this.redraw(true)
        return

      // Move a range's handles. A knob and the ghost belong to the range.
      case 'stepHandle':
        return this.ranges.get(held)?.step(act.steps)
      case 'nextHandle':
        return this.ranges.get(held)?.next()
      case 'grabHandle':
        return this.grab(up!, act.handle, values[1] as DragCallbacks)
      case 'dropHandle':
        return this.ranges.get(up!)?.drop()
      case 'sendDocument': {
        const form = this.forms.get(up!)
        if (form && node === null) this.documents.submit(form)
      }
    }
  }

  /** pressButton presses a button that is enabled, playing its sound. */
  private pressButton(held: Held): void {
    if (held.node?.disabled || !this.accepts(held)) return
    this.sound(held.node?.sound)
    this.send(held)
  }

  /**
   * send reports a press on held's node, or on the panel its layout names
   * action, after the edits the player made before it.
   */
  private send(held: Held, action?: string): void {
    for (const each of this.panels.all(held.mod)) {
      this.inputs.get(each)?.commit()
    }
    this.press(held.mod, held.part.key, action)
  }

  /** submit presses the button in an entry's menu that Enter presses. */
  private submit(entry: Held): void {
    const menu = this.surfaceOf(entry)
    const button = [...this.panels.all(entry.mod)].find(
      (held) =>
        held.node?.submits &&
        held.node.kind === Kind.BUTTON &&
        this.surfaceOf(held) === menu,
    )
    if (button && this.panels.lives(button)) this.pressButton(button)
  }

  /** point follows the pointer onto or off held's panel. */
  private point(held: Held, over: boolean): void {
    // Skip a repeated event, and sound the pointer's arrival.
    const { motion, node } = held
    if (motion.over === over) return
    motion.over = over
    if (over) this.sound(node?.hoverSound)

    // Show or hide its tooltip and its hover style.
    this.panels.tip(held, over ? tipOf(node) : null)
    this.panels.paint(held)
  }

  /** retip shows what changed under the pointer at once. */
  private retip(held: Held): void {
    const { shown, node, motion } = held
    const stale =
      shown?.tip === 'ability'
        ? shown.ability !== node?.ability ||
          shown.player !== (node.abilityPlayer ?? 0)
        : shown?.tip === 'item'
          ? shown.item !== node?.item
          : shown?.tip === 'text' && !node?.tooltip
    if (stale) this.panels.tip(held, motion.over ? tipOf(node) : null)
  }

  /** focus follows the keyboard onto or off an entry or a range. */
  private focus(held: Held, on: boolean): void {
    // A range outlines the handle the keyboard steps.
    const range = this.ranges.get(held)
    if (range) {
      range.focus(on)
      return
    }

    // An entry that lets the keyboard go commits what it shows.
    if (!on) this.inputs.get(held)?.commit()
    if (held.motion.focused === on) return
    held.motion.focused = on
    this.panels.paint(held)
  }

  /** wheel sends a slider's wheel step with the pointer's place on it. */
  private wheel(held: Held, delta: number): boolean {
    // A slider that did not ask for the wheel leaves the event unhandled.
    const input = held.node?.input
    if (input?.case !== 'slider' || !input.value.wheel) return false
    if (!this.takesEdits(held)) return false
    const fraction = pointerShare(this.panorama, held.panel)
    if (fraction === null) return false

    // It never seeks the slider, so it joins no echo.
    this.change?.(held.mod, held.part.key, {
      case: 'wheel',
      value: { delta, fraction },
    })
    return true
  }

  /** grab starts the drag of a range's handle, which carries the ghost. */
  private grab(range: Held, handle: number, drag: DragCallbacks): boolean {
    // Center the ghost on the pointer.
    if (!this.ranges.get(range)?.grab(handle)) return false
    const ghost = range.kids.find((kid) => kid.part.name === 'RangeGhost')
    drag.displayPanel = ghost?.panel ?? null
    drag.offsetX = 0
    drag.offsetY = 0
    return true
  }

  /** redraw draws the last screen again if changed, and returns changed. */
  private redraw(changed: boolean): boolean {
    if (changed) this.draw(this.last)
    return changed
  }

  /** chooseRow tells the mod the player chose the row with key, if any. */
  private chooseRow(mod: string, id: string, key: string): void {
    if (key !== '') this.change?.(mod, id, { case: 'row', value: key })
  }

  /**
   * measureLists reads the height each list was laid out at, and draws again
   * shortly when one changed or is not laid out yet.
   */
  private measureLists({ mod, rows, seen }: Draw): void {
    const changed = rows.lists.filter((id) => {
      const held = seen.has(id) && this.panels.find(mod, id)
      return held && this.lists.measure(mod, id, layoutSize(held.panel)[1])
    })
    if (changed.length !== 0) {
      this.agenda.once('lists', 0, () => this.draw(this.last))
    }
  }

  /**
   * gate shows or hides each part that follows the player's game: one that
   * hides in chat gives way while the chat box is open, and one that follows a
   * voice shows while its player is heard. The game says nothing as either
   * changes, so gate returns whether to read again.
   */
  private gate(): boolean {
    // Read the chat box, found again once the game rebuilt it, and the voice
    // marks, each only where a part follows it.
    const gated = this.gated.filter((held) => held.panel.IsValid())
    const chat = gated.some(({ node }) => node?.hideInChat)
    const voice = gated.some(({ node }) => node?.speaking)
    if (chat && !this.chatBox?.IsValid()) {
      this.chatBox = findChatBox(this.parent)
    }
    const open = chat && (this.chatBox?.BHasClass?.(CHAT_OPEN) ?? false)
    const heard = voice
      ? (this.voices ??= new Voices(this.parent)).read(wallTime())
      : nobody

    // Show each by what the game shows now.
    for (const held of gated) {
      const { hideInChat, speaking } = held.node ?? {}
      const shown = !(hideInChat && open) && (!speaking || heard.has(speaking))
      this.panels.show(held, shown)
    }
    return voice || (chat && this.chatBox !== null)
  }

  /** sound plays a sound event the game can hold. */
  private sound(name: string | undefined): void {
    if (name && isSoundEvent(name)) this.panorama.PlaySound?.(name)
  }

  /** linksOf resolves the files mod's nodes name in its content addon. */
  private linksOf(mod: string): Links {
    // Log once each file the host gives no URL, so its panel draws empty.
    const url = (kind: string, path: string, file: string | null) => {
      const found =
        file === null ? null : (this.layouts?.url(mod, file) ?? null)
      if (found === null && !this.refused.has(`${mod}/${path}`)) {
        this.refused.add(`${mod}/${path}`)
        this.panorama.Msg(
          `[Modlock] ${mod} ${kind} ${path} has no content to load`,
        )
      }
      return found
    }
    return {
      layout: (path) => url('layout', path, isLayoutPath(path) ? path : null),

      // The build writes a layout beside each sheet, which names only it.
      sheets: (paths) =>
        (this.layouts ? paths : [])
          .filter(isSheetPath)
          .flatMap((path): [string, string][] => {
            const found = url('style sheet', path, sheetLayout(path))
            return found === null ? [] : [[path, found]]
          }),

      // An image that names the addon draws only when the host knows it.
      image: (path) => {
        if (!path.includes(addonPlace)) return path
        const addon = this.layouts
          ? this.layouts.addon(mod)
          : this.mods.get(mod)?.addon
        return addon && isAddonName(addon)
          ? path.split(addonPlace).join(addon)
          : ''
      },
    }
  }
}

/**
 * createDrawing returns a drawing that makes every report through one
 * function, so a host's switch over the report handles each kind.
 */
export function createDrawing(
  panorama: Panorama,
  parent: Panel,
  report: (report: DrawingReport) => void,
  layouts?: Layouts,
  menuHost?: MenuHost,
  overShop?: Panel,
): Drawing {
  return new Drawing(
    panorama,
    parent,
    (mod, node, action) =>
      report(
        action === undefined
          ? { case: 'press', value: { mod, node } }
          : { case: 'action', value: { mod, node, action, payload: '' } },
      ),
    layouts,
    (mod, node, value) =>
      report({ case: 'input', value: { mod, node, value } }),
    menuHost,
    (mod, node, first, count, focus) =>
      report({ case: 'window', value: { mod, node, first, count, focus } }),
    overShop,
  )
}

/** flowAround returns how the nearest of the mod's nodes at up lays out children. */
function flowAround(up: Held | null): Flow | undefined {
  let at = up
  while (at && !at.node) at = at.up
  return at?.node?.style?.flow
}

/** isGated reports whether a node follows the chat box or a voice. */
function isGated(node: Node | null | undefined): boolean {
  return !!node?.hideInChat || !!node?.speaking
}

/** tipOf returns what a node shows under the pointer. */
function tipOf(node: Node | null): Tip | null {
  const { ability, abilityPlayer: player = 0, item, tooltip } = node ?? {}
  if (ability) return { tip: 'ability', ability, player }
  if (item) return { tip: 'item', item }
  return tooltip ? { tip: 'text', text: tooltip } : null
}
