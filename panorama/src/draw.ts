// Drawing turns each mod's tree into stock panels. It runs no mod code: every
// property it writes comes from a typed field of the tree, and a node becomes
// one of the stock panel types. A node keeps its panel across style changes,
// so a transition animates them: a property the new style drops returns to
// its resting value, and only a property with none makes a new panel.
//
// The drawing decides which panel shows each node and when it goes. The
// modules in draw/ do the rest: paint.ts writes a panel's look, input/ takes
// the player's edits, layout/ loads the files of a mod whose content the host
// reviewed, and the others run menus, lists, clocks, timelines and sounds.
// All of them reach the game only through the Panorama the drawing is given,
// so a host's own interface script may draw the screens it receives another
// way.

import { Frame, type Screen, type Tree } from '../../src/wasm/ui/ui.pb.js'
import { LabelClocks, now } from './draw/clock.js'
import { SoundCues } from './draw/cues.js'
import type { Drawn } from './draw/drawn.js'
import { Gates, isGated } from './draw/gate.js'
import { type Change, InputControls } from './draw/input/controls.js'
import { Documents } from './draw/input/document.js'
import { ListRows } from './draw/input/rows.js'
import type { Layouts } from './draw/layout/addon.js'
import { LayoutLoader } from './draw/layout/loader.js'
import { Lists, type Window } from './draw/list.js'
import { HudFrame, type Measured, measureRoots } from './draw/measure.js'
import { type MenuHost, Menus, type Surface } from './draw/menu.js'
import { Painter } from './draw/look/paint.js'
import type { Panel, Panorama } from './draw/panel.js'
import { ModTimelines } from './draw/timeline.js'
import { type Pass, TreeDrawer } from './draw/tree.js'

export { clockText } from './draw/clock.js'
export { CHAT_OPEN } from './draw/gate.js'
export type { Change } from './draw/input/controls.js'
export {
  AddonLayouts,
  addonLayout,
  isLayoutPath,
  isSheetPath,
  type Layouts,
  sheetLayout,
} from './draw/layout/addon.js'
export type { Box, Measured } from './draw/measure.js'
export type { Panel, Panorama } from './draw/panel.js'
export {
  inputCommand,
  type InputValue,
  pressCommand,
  windowCommand,
} from './wire/commands.js'
export {
  actionCommand,
  isRouteName,
  layoutDataAttribute,
  layoutDataChanged,
  layoutModAttribute,
  layoutNodeAttribute,
  layoutUnloadingAttribute,
  maxActionPayload,
  routeAttribute,
} from './wire/data.js'

/**
 * Press reports a press on a mod's button, or, with action, on the panel of
 * the layout node that a binding names action.
 */
export type Press = (mod: string, node: string, action?: string) => void

/**
 * DrawnMod is one mod's UI lifetime, its run and its drawn nodes; the root's id
 * is empty.
 */
interface DrawnMod {
  readonly generation: bigint
  readonly run: bigint
  readonly frame: Frame
  readonly overShop: boolean
  readonly followsPlacement: boolean
  readonly nodes: ReadonlyMap<string, Drawn>
}

/** Layer is a full-screen panel that trees hang from, and the HUD's frame in it. */
interface Layer {
  readonly panel: Panel
  readonly hud: HudFrame
}

/**
 * Drawing keeps the panels of every mod's tree under one parent, or under two
 * when the host gives another for the trees that stay up over the shop.
 */
export class Drawing {
  /** mods holds what the last draw drew of each mod. */
  private readonly mods = new Map<string, DrawnMod>()

  /** last is the screen last drawn, which a scrolled list draws again. */
  private last: Screen | null = null

  private readonly painter: Painter
  private readonly loader: LayoutLoader
  private readonly inputs: InputControls
  private readonly documents: Documents
  private readonly menus: Menus
  private readonly lists: Lists
  private readonly rows: ListRows
  private readonly clocks: LabelClocks
  private readonly cues: SoundCues
  private readonly timelines: ModTimelines
  private readonly gates: Gates
  private readonly tree: TreeDrawer
  /** under holds the trees the host may hide while the shop is open. */
  private readonly under: Layer
  /** over holds the trees whose root asks to stay up over the shop. */
  private readonly over: Layer

  constructor(
    private readonly panorama: Panorama,
    parent: Panel,
    private readonly press: Press,
    layouts?: Layouts,
    private readonly change?: Change,
    menuHost?: MenuHost,
    window?: Window,
    overShop?: Panel,
  ) {
    // The parts that only need the game or the panels as last drawn.
    this.painter = new Painter(panorama, (...at) => this.current(...at))
    this.loader = new LayoutLoader(panorama, this.painter, layouts)
    this.documents = new Documents(panorama, menuHost)
    this.menus = new Menus(panorama, menuHost)
    this.cues = new SoundCues(panorama)
    this.gates = new Gates(panorama, parent)
    this.clocks = new LabelClocks(
      panorama,
      (what, fn) => this.painter.attempt(what, fn),
      () => this.all(),
    )

    // A host with one layer draws every interface in it.
    this.under = { panel: parent, hud: new HudFrame(panorama, parent) }
    this.over = overShop
      ? { panel: overShop, hud: new HudFrame(panorama, overShop) }
      : this.under

    // A list draws its screen again as it scrolls, and tells the mod which
    // row the player chose.
    this.lists = new Lists(window)
    this.rows = new ListRows(
      panorama,
      this.lists,
      () => this.draw(this.last),
      (mod, id, key) => this.change?.(mod, id, { case: 'row', value: key }),
    )

    // Timelines repaint the nodes they name, and play sounds as cues do.
    this.timelines = new ModTimelines((mod) => ({
      schedule: (seconds, callback) => panorama.Schedule?.(seconds, callback),
      now,
      look: (measure) => this.retime(mod, measure),
      play: (sound, seconds) => this.cues.play(mod, sound, seconds),
    }))

    // An input answers the player while the node that holds it is live.
    this.inputs = new InputControls({
      panorama,
      change,
      attempt: (what, fn) => this.painter.attempt(what, fn),
      write: (panel, name, value) => this.painter.write(panel, name, value),
      current: (mod, id, panel) => {
        const drawn = this.current(mod, id, panel)
        if (!drawn) return undefined
        return {
          control: drawn.control,
          slider: drawn.slider,
          disabled: drawn.disabled,
          sound: drawn.sound,
          menuEpoch: drawn.menu?.epoch,
          menuAccepts: this.accepts(drawn.menu),
        }
      },
      onFocus: (mod, id, panel, focused) => this.focus(mod, id, panel, focused),
      onSubmit: (mod, id, panel) => this.submit(mod, id, panel),
    })

    // The tree draws each node with the parts above.
    const { painter, loader, inputs, documents, menus, clocks, timelines } =
      this
    const parts = {
      panorama,
      painter,
      loader,
      inputs,
      documents,
      menus,
      clocks,
      timelines,
    }
    this.tree = new TreeDrawer(parts, {
      current: (mod, id, panel) => this.current(mod, id, panel),
      accepts: (menu) => this.accepts(menu),
      stock: () => !!menuHost?.stock(),
      point: (mod, id, over) => this.point(mod, id, over),
      activate: (mod, id, panel) => this.activate(mod, id, panel),
      act: (mod, id, action) => this.pressAfterEdits(mod, id, action),
      change,
    })
  }

  /** scoreboard takes the game's scoreboard action, including key-up. */
  scoreboard(pressed: boolean): void {
    this.menus.scoreboard(pressed)
  }

  /**
   * release notifies every loaded layout that it is leaving, hides every
   * tooltip, shop card and ability window the mods' panels show, and stops
   * the sounds their cues started, as the player leaves: the game's windows,
   * sounds and layout scripts outlast the panels.
   */
  release(): void {
    // Drop locally owned input before notifying a departing layout.
    this.menus.close()
    this.documents.cancel()
    const nodes = this.all()
    this.loader.notifyUnloading(nodes)
    for (const each of nodes) this.painter.untip(each)
    this.cues.release()
  }

  /** draw makes the panels match screen, keeping each panel whose node stays. */
  draw(screen: Screen | null): void {
    // Delete the trees of mods the screen no longer holds. A mod gone from the
    // screen stops its sounds and, back, plays only the cues that come after.
    this.last = screen
    const trees = new Map(
      (screen?.trees ?? []).map((tree) => [tree.mod ?? '', tree]),
    )
    const dropped = [...this.mods].filter(([mod]) => !trees.has(mod))
    this.tree.clear(dropped.map(([, drawn]) => drawn.nodes))
    for (const [mod] of dropped) {
      this.mods.delete(mod)
      this.loader.drop(mod)
      this.lists.drop(mod)
    }
    this.cues.prune(trees)
    this.timelines.prune(trees)

    // Draw each mod's tree, then tell its layouts what changed.
    for (const [mod, tree] of trees) {
      this.drawTree(mod, tree, !!screen?.paused)
    }
    this.loader.finish()

    // Bind each layout's panels now that its script has read the new data,
    // and show the nodes that follow the chat box or a voice by what the
    // game shows now.
    const nodes = this.all()
    for (const each of nodes) each.bindings?.settle()
    this.gates.hold(nodes.filter(isGated))
    this.menus.finish()
    this.documents.check()
  }

  /**
   * placement reads where the screen laid out each mod whose root follows
   * placement, in layout units from the screen's top left. Both layers fill
   * the screen, so one measures for both. The HUD's frame is made only once a
   * mod follows placement.
   */
  placement(): Map<string, Measured> {
    return measureRoots(
      this.under.panel,
      () => this.under.hud.panel(),
      new Map(
        [...this.mods]
          .filter(([, drawn]) => drawn.followsPlacement)
          .map(([mod, drawn]) => [mod, drawn.nodes.values()]),
      ),
    )
  }

  /** all returns every node as last drawn. */
  private all(): Drawn[] {
    return [...this.mods.values()].flatMap((drawn) => [...drawn.nodes.values()])
  }

  /**
   * current returns the node as last drawn while it still holds panel, which
   * the game still holds.
   */
  private current(mod: string, id: string, panel: Panel): Drawn | undefined {
    const drawn = this.mods.get(mod)?.nodes.get(id)
    return drawn?.panel === panel && panel.IsValid() ? drawn : undefined
  }

  /** accepts reports whether a node of menu, if any, takes input now. */
  private accepts(menu: Surface | undefined): boolean {
    return !menu || this.menus.accepts(menu)
  }

  /** drawTree draws one mod's nodes from its root down, in its region. */
  private drawTree(mod: string, tree: Tree, paused: boolean): void {
    // Index the mod's nodes by id, each list's as the panels of the rows it
    // shows, and take the files and routes its layouts load with.
    const nodes = new Map(
      (tree.nodes ?? []).map((node) => [node.id ?? '', node]),
    )
    const lists = this.lists.expand(mod, nodes)
    const routes = this.loader.follow(mod, tree.addon ?? '', nodes.values())

    // A clear followed by a redraw can share one sampled screen. Its new
    // generation still replaces the previous layout and its script state, and
    // so does a new run of the mod.
    const generation = tree.generation ?? 0n
    const run = tree.run ?? 0n
    const old = this.mods.get(mod)
    const alive = old?.generation === generation && old.run === run

    // A root moved to another frame or layer hangs from another panel, so it
    // is drawn anew as for a new lifetime.
    const root = nodes.get('') ?? { id: '' }
    const frame = root.frame ?? Frame.SCREEN
    const overShop = !!root.overShop
    const layer = overShop ? this.over : this.under
    const same = alive && old.frame === frame && old.overShop === overShop
    if (old && !same) this.tree.clear([old.nodes])

    // Draw the nodes, reusing panels only within the same UI lifetime.
    const pass: Pass = {
      mod,
      run,
      nodes,
      previous: same ? old.nodes : new Map(),
      drawn: new Map(),
    }
    this.tree.draw(pass, root, {
      parent: frame === Frame.HUD ? layer.hud.panel() : layer.panel,
      region: tree.region,
    })
    this.rows.bind(mod, lists, pass.drawn)
    this.loader.sendRoutes(mod, routes, pass.previous, pass.drawn)
    this.tree.retire(pass)

    // Play what the mod's cues and timelines start on the drawn nodes.
    this.mods.set(mod, {
      generation,
      run,
      frame,
      overShop,
      followsPlacement: !!root.followsPlacement,
      nodes: pass.drawn,
    })
    this.cues.sync(mod, generation, root.cues ?? [])
    this.timelines.sync(mod, generation, root.timelines ?? [], paused)
  }

  /**
   * retime paints the look the mod's timelines now give the nodes of
   * measure, a scan of at most a tree's nodes for each step that changes one.
   */
  private retime(mod: string, measure: string): void {
    for (const drawn of this.mods.get(mod)?.nodes.values() ?? []) {
      if (drawn.measure === measure && drawn.panel.IsValid()) {
        this.tree.retime(mod, drawn)
      }
    }
  }

  /**
   * point answers the pointer entering or leaving a node's panel, skipping a
   * repeated event and a panel the game has dropped.
   */
  private point(mod: string, id: string, over: boolean): void {
    const drawn = this.mods.get(mod)?.nodes.get(id)
    if (drawn && drawn.over !== over && drawn.panel.IsValid()) {
      this.painter.hover(drawn, over)
    }
  }

  /**
   * focus answers an entry taking or losing the keyboard. One that lets it go
   * commits what it shows.
   */
  private focus(mod: string, id: string, panel: Panel, focused: boolean): void {
    const drawn = this.current(mod, id, panel)
    if (!drawn) return
    if (!focused) this.inputs.commit(mod, id, panel)
    this.painter.focus(drawn, focused)
  }

  /** submit presses the button marked to submit when Enter ends an entry. */
  private submit(mod: string, id: string, panel: Panel): void {
    // Only a button that shares the entry's menu can take its Enter.
    const entry = this.current(mod, id, panel)
    if (!entry) return
    for (const [button, drawn] of this.mods.get(mod)?.nodes ?? []) {
      if (drawn.submits && drawn.menu === entry.menu) {
        this.activate(mod, button, drawn.panel)
        return
      }
    }
  }

  /**
   * activate presses a button that is live, enabled and in an open menu if in
   * any, playing its sound.
   */
  private activate(mod: string, id: string, panel: Panel): void {
    const drawn = this.current(mod, id, panel)
    if (!drawn || drawn.disabled || !this.accepts(drawn.menu)) return
    if (drawn.sound) this.panorama.PlaySound?.(drawn.sound)
    this.pressAfterEdits(mod, id)
  }

  /**
   * pressAfterEdits commits every gathered edit of mod's interface and then
   * reports a press, so the press reaches the mod after the values the player
   * sees.
   */
  private pressAfterEdits(mod: string, id: string, action?: string): void {
    for (const [each, drawn] of this.mods.get(mod)?.nodes ?? []) {
      this.inputs.commit(mod, each, drawn.panel)
    }
    if (action === undefined) this.press(mod, id)
    else this.press(mod, id, action)
  }
}
