// Drawing turns each mod's tree into stock panels. It runs no mod code: every
// property it writes comes from a typed field of the tree, and a node becomes
// one of the stock panel types. A node keeps its panel across style changes,
// so a transition animates them: a property the new style drops returns to
// its resting value, and only a property with none makes a new panel. Styles
// stack on a panel: the node's own, its hover's while the pointer is over it,
// and a phase over both: the enter style for one frame after the panel is
// made, a cycle's far end, or the exit style while a node that left the tree
// eases out before its panel goes.
//
// An input keeps the player's edit until the mod draws a new value for it,
// and sends each edit through Change, a text entry's and a slider's at most
// once each tenth of a second.
//
// A layout node is the one exception to stock panels: a host that has
// reviewed a mod's content addon passes Layouts, and the drawing loads the
// mod's layout into the node's panel; without Layouts the panel stays empty
// and the drawing logs it once.
// The same hosts load the mod's style sheets, which the root lists: the first
// into the mod's root panel, and each later one into a panel nested inside the
// one before, so the mod's classes match only its own panels and a later
// sheet wins. A node's classes change one by one, so a sheet's transitions
// run.
// A node that hides in chat hides while the game's chat box is open, which
// shows the chat history itself. The game marks the open box with a class
// and says nothing as it opens, so the drawing reads the class each tenth of
// a second while such a node shows.
// A route node draws nothing and hands its value to each of the mod's
// layouts. The drawing reaches the game only through the Panorama it is
// given, so a host's own interface script may draw the screens it receives
// another way.

import {
  type Flow,
  Frame,
  Kind,
  type Node,
  type Range,
  type Region,
  type Screen,
  type Slider,
  type Timeline,
  type Tree,
  type UiInputEvent,
} from '../../src/wasm/ui/ui.pb.js'
import { LayoutBindings } from './draw/layout/binding.js'
import {
  base64Url,
  isRouteName,
  layoutDataAttribute,
  layoutDataChanged,
  layoutModAttribute,
  layoutNodeAttribute,
  layoutUnloadingAttribute,
  routeAttribute,
  utf8,
} from './wire/data.js'
import { Documents, type Form } from './draw/input/document.js'
import { LabelClocks, type Ticking } from './draw/clock.js'
import { encodeInput, InputControls, maxKey } from './draw/input/controls.js'
import { SoundCues } from './draw/cues.js'
import {
  type Control,
  type Cycling,
  entryFocused,
  layerOf,
  resolveNode,
  rest,
  soundOf,
  styleOf,
} from './draw/style.js'
import { Lists, type Window } from './draw/list.js'
import { type MenuHost, Menus, type Surface } from './draw/menu.js'
import { RangeControl } from './draw/input/range.js'
import { Timelines } from './draw/timeline.js'
import { Voices } from './voice.js'

export { clockText } from './draw/clock.js'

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

/** Panel is the part of a game panel the drawing uses. */
export interface Panel {
  readonly id: string
  readonly paneltype: string
  hittest: boolean
  enabled: boolean
  text: string
  /** value is a native slider's position from 0 to 1. */
  value: number
  /**
   * actuallayoutwidth is the panel's laid-out width in window pixels, which
   * equals layout units only where the UI scale is 1, as at 1080 lines.
   */
  readonly actuallayoutwidth?: number
  /** actualuiscale_x is window pixels per horizontal layout unit. */
  readonly actualuiscale_x?: number
  /** actuallayoutheight is the panel's laid-out height in window pixels. */
  readonly actuallayoutheight?: number
  /** actualuiscale_y is window pixels per vertical layout unit. */
  readonly actualuiscale_y?: number
  /** GetPositionWithinWindow returns the panel's origin in window pixels. */
  GetPositionWithinWindow?(): { x: number; y: number }
  /** checked reports whether a toggle button is checked. */
  checked: boolean
  visible: boolean
  readonly style: Record<string, string | null>
  IsValid(): boolean
  /** GetParent and BHasClass find and read the game's chat box. */
  GetParent?(): Panel | null
  BHasClass?(name: string): boolean
  /** FindChildrenWithClassTraverse finds the top bar's players by class. */
  FindChildrenWithClassTraverse?(name: string): Panel[]
  BHasKeyFocus?(): boolean
  BHasDescendantKeyFocus?(): boolean
  SetFocus?(): void
  /** SetAcceptsFocus lets a panel made without acceptsfocus take the focus. */
  SetAcceptsFocus?(accepts: boolean): void
  GetChild(index: number): Panel | null
  FindChildTraverse(id: string): Panel | null
  MoveChildBefore(child: Panel, before: Panel): void
  MoveChildAfter(child: Panel, after: Panel): void
  SetImage(path: string): void
  SetPanelEvent(event: string, handler: () => void): void
  SetAttributeString(name: string, value: string): void
  AddClass(name: string): void
  RemoveClass(name: string): void
  BLoadLayout(
    path: string,
    overrideExisting: boolean,
    partial: boolean,
  ): boolean
  DeleteAsync(seconds: number): void
  SetDialogVariable(name: string, value: string): void
  /** AddOption, SetSelected and GetSelected hold a dropdown's options. */
  AddOption(option: Panel): void
  SetSelected(id: string): void
  GetSelected(): Panel | null
}

/**
 * Panorama is the part of the game's script API the drawing uses. CreatePanel
 * takes the properties a panel is made with only when there are some, since
 * the game refuses an undefined argument. PlaySound plays one of the game's
 * sound events and returns what StopSound stops, if anything; a host without
 * sound leaves them out.
 */
export interface Panorama {
  CreatePanel(
    type: string,
    parent: Panel,
    id: string,
    properties?: Record<string, string>,
  ): Panel
  DispatchEvent(event: string, ...values: unknown[]): void
  Msg(...values: unknown[]): void
  PlaySound?(sound: string): number | void
  StopSound?(playing: number): void
  /** MousePosition returns the cursor's position in window pixels. */
  MousePosition?(): { x: number; y: number }
  /** RegisterEventHandler binds a native event to this panel's lifetime. */
  RegisterEventHandler?(
    event: string,
    panel: Panel,
    handler: (...args: never[]) => boolean | void,
  ): void
  /**
   * Schedule runs callback after seconds. Without it, nothing eases in or
   * cycles and each edit sends at once.
   */
  Schedule?(seconds: number, callback: () => void): void
  /**
   * Localize returns token's text in the player's language, with the
   * dialog variables panel holds. Without it, a label shows its token.
   */
  Localize?(token: string, panel: Panel): string
  /**
   * Language returns the game's active language name (such as "english",
   * "spanish", or "japanese"). Without it, the server keeps its default.
   */
  Language?(): string
}

/**
 * Press reports a press on a mod's button, or, with action, on the panel of
 * the layout node that a binding names action.
 */
export type Press = (mod: string, node: string, action?: string) => void

/** InputValue is the value a player gives one of a mod's inputs. */
export type InputValue = Exclude<
  UiInputEvent['value'],
  { case: undefined } | undefined
>

/** Change reports a change the player made to a mod's input. */
export type Change = (mod: string, node: string, value: InputValue) => void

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
    const addon = this.addons.get(mod)
    return addon ? addonLayout(addon, path) : null
  }

  addon(mod: string): string | null {
    return this.addons.get(mod) || null
  }

  unloaded(): void {}
}

/**
 * addonLayout returns the URL of the layout at path, a path isLayoutPath
 * accepts, inside the content addon addon, where the build writes it.
 */
export function addonLayout(addon: string, path: string): string {
  return `file://{resources}/layout/${addon}/${path}`
}

/**
 * isLayoutPath reports whether path names a layout inside a mod's addon: one
 * or more segments of letters, digits, '_', '-' and '.', none of them "..",
 * ending in ".xml". The screen comes from the game server, so the drawing
 * checks the path before a host joins it to the addon's layout directory.
 */
export function isLayoutPath(path: string): boolean {
  return isAddonPath(path, '.xml')
}

/**
 * isSheetPath reports whether path names a style sheet inside a mod's addon,
 * as isLayoutPath does a layout, ending in ".css".
 */
export function isSheetPath(path: string): boolean {
  return isAddonPath(path, '.css')
}

/**
 * sheetLayout is the path of the layout the build writes beside the sheet at
 * path, which includes the sheet and nothing else.
 */
export function sheetLayout(path: string): string {
  return `${path}.xml`
}

/** isAddonPath reports whether path names a file ending in extension inside an addon. */
function isAddonPath(path: string, extension: string): boolean {
  return (
    path.endsWith(extension) &&
    path.split('/').every((part) => /^[\w.-]+$/.test(part) && part !== '..')
  )
}

/** addonPlace is the place in an image's path that names the mod's addon. */
const addonPlace = '{addon}'

/**
 * isAddonName reports whether name can name a content addon: one path
 * segment of letters, digits, '_', '-' and '.', other than "..".
 */
function isAddonName(name: string): boolean {
  return /^[\w.-]+$/.test(name) && name !== '..'
}

/** isClassName reports whether name can be a panel's class: letters, digits, '_' and '-'. */
function isClassName(name: string): boolean {
  return /^[\w-]+$/.test(name)
}

/** isSlug reports whether name can be a mod's slug: lowercase letters and digits joined by single hyphens. */
function isSlug(name: string): boolean {
  return /^[a-z0-9]+(-[a-z0-9]+)*$/.test(name)
}

/** isNodeId reports whether id can be a node's: up to 64 letters, digits, '_', '-', '.' and ':'. */
function isNodeId(id: string): boolean {
  return /^[\w.:-]{1,64}$/.test(id)
}

/**
 * pressCommand is the console command that presses node in mod's interface.
 * The game server hears it with the sending player, so any player's game can
 * press by running it.
 */
export function pressCommand(mod: string, node: string): string {
  if (isSlug(mod) && isNodeId(node)) {
    return `modlockpress ${mod} ${node}`
  }
  return ''
}

/**
 * inputCommand is the console command that sends value to the input node in
 * mod's interface, as pressCommand sends a press: text as unpadded base64url
 * of its UTF-8, cut to the 240 bytes the host takes, a number in decimal, a
 * toggle's state as 1 or 0, a choice as its index, a wheel step as
 * wheel:direction:fraction, a hold on a range's handle as
 * range:phase:handle, which a move or release follows with every handle's
 * value, and a list's chosen row as row: and its key in unpadded base64url.
 */
export function inputCommand(
  mod: string,
  node: string,
  value: InputValue,
): string {
  if (isSlug(mod) && isNodeId(node)) {
    return `modlockinput ${mod} ${node} ${encodeInput(value)}`
  }
  return ''
}

/**
 * windowCommand is the console command that asks for the run of rows of the
 * list node in mod's interface that starts at first and is count long, and
 * names the focused row's key, if any, in unpadded base64url.
 */
export function windowCommand(
  mod: string,
  node: string,
  first: number,
  count: number,
  focus: string,
): string {
  if (!isSlug(mod) || !isNodeId(node)) return ''
  const window = `modlockwindow ${mod} ${node} ${first} ${count}`
  return focus === '' ? window : `${window} ${base64Url(utf8(focus, maxKey))}`
}

/**
 * followTick is how often the drawing reads the chat box and the voice marks
 * while a node that follows them is drawn, in seconds.
 */
const followTick = 0.1

/** nobody is the names heard where no node follows a voice. */
const nobody: ReadonlySet<string> = new Set()

/** CHAT_BOX is the id of the game's chat box, a CitadelChat, in its HUD. */
const CHAT_BOX = 'Chat'

/**
 * CHAT_OPEN is the class the game keeps on its chat box while the player
 * types in it and reads its history.
 */
export const CHAT_OPEN = 'ChatExpanded'

/**
 * findChatBox returns the game's chat box in the interface panel sits in, or
 * null where there is none.
 */
function findChatBox(panel: Panel): Panel | null {
  let top = panel
  for (let up = top.GetParent?.(); up; up = up.GetParent?.()) top = up
  const box = top.FindChildTraverse(CHAT_BOX)
  return box?.paneltype === 'CitadelChat' ? box : null
}

/**
 * reclass moves panel from the classes had to those in want, one by one so a
 * sheet's transitions run.
 */
function reclass(
  panel: Panel,
  had: readonly string[],
  want: readonly string[],
): void {
  for (const name of new Set(had)) {
    if (!want.includes(name)) {
      panel.RemoveClass(name)
    }
  }
  for (const name of new Set(want)) {
    if (!had.includes(name)) {
      panel.AddClass(name)
    }
  }
}

/** now returns the wall time in seconds. */
function now(): number {
  return Date.now() / 1000
}

/**
 * Tip is what a node's panel shows under the pointer: nothing, its text, its
 * item's shop card or its ability's window.
 */
type Tip = '' | 'text' | 'item' | 'ability'

/**
 * Drawn is one node's panel, its parent, the properties it was made with as
 * JSON, and its style: the node's own, its hover's, the phase over both, its
 * exit style and how long it eases out, and what the panel holds now. It
 * keeps the node's pointer feedback for the panel's events, and which of its
 * tooltip and its item's shop card shows. An input records its control and the
 * mod's value as last drawn. A layout node's panel also records the layout's
 * URL, whether it loaded, whether it was told it is leaving, and the data set
 * on it. A root records its sheets' layout URLs and the panels nested for the
 * sheets after the first, and every panel its classes.
 */
interface Drawn {
  menu?: Surface
  form?: Form
  panel: Panel
  parent: Panel
  made: string
  style: Record<string, string>
  hover: Record<string, string>
  phase: Record<string, string>
  exit: Record<string, string>
  exitSeconds: number
  cycle: Cycling | null
  written: Record<string, string>
  control: Control | null
  slider: Slider | undefined
  /** range draws a range input and drives the player's hold on it. */
  range: RangeControl | null
  value: string
  over: boolean
  focused: boolean
  tooltip: string
  item: number
  ability: number
  abilityPlayer: number
  tipped: Tip
  sound: string
  hoverSound: string
  disabled: boolean
  layout: string | null
  loaded: boolean
  /** bindings binds the named panels of a loaded layout, else null. */
  bindings: LayoutBindings | null
  unloading: boolean
  data: string
  sheets: string
  nested: Panel[]
  classes: string[]
  /** parentFlow is how the node's parent lays it out. */
  parentFlow: Flow | undefined
  /** timed and timedClasses are the look the mod's timelines give the node. */
  timed: Record<string, string>
  timedClasses: string[]
  clock: Ticking | null
  hideInChat: boolean
  /** speaking is the player name whose voice shows the node, or ''. */
  speaking: string
  /** submits marks the button Enter in an entry of its menu presses. */
  submits: boolean
  /** measure is the name the node's bounds are reported by, or ''. */
  measure: string
}

/** Box is a panel's bounds in layout units: x, y, width and height. */
export type Box = readonly [number, number, number, number]

/**
 * Measured is where the screen lays out one mod's interface: the screen's
 * size, the HUD's frame, and the bounds of each node the tree measures.
 */
export interface Measured {
  readonly screen: readonly [number, number]
  readonly hud: Box
  readonly boxes: ReadonlyMap<string, Box>
}

/**
 * hudFrameClass is the game's class for a panel that fills the box its HUD
 * lays out in: the screen, or its middle 1920 layout units when the player
 * keeps a wide screen's HUD there. The game's HUD sheet sizes it, so the
 * frame follows the player's setting as it changes.
 */
const hudFrameClass = 'clamp_width'

/**
 * subtree returns every live loaded layout in previous whose panel is root's
 * or descends from it, including through nested sheet panels.
 */
function subtree(previous: ReadonlyMap<string, Drawn>, root: Drawn): Drawn[] {
  // Only live loaded layouts not already marked unloading need a notice.
  const live = [...previous.values()].filter(
    (each) => each.loaded && !each.unloading && each.panel.IsValid(),
  )
  if (live.length === 0) {
    return []
  }

  // Map each drawn panel and nested sheet panel to its parent panel.
  const parents = new Map<Panel, Panel>()
  for (const each of previous.values()) {
    parents.set(each.panel, each.parent)
    let host = each.panel
    for (const sheet of each.nested) {
      parents.set(sheet, host)
      host = sheet
    }
  }

  // Keep only the layouts hanging at or under root's panel.
  return live.filter((each) => {
    for (let at: Panel | undefined = each.panel; at; at = parents.get(at)) {
      if (at === root.panel) {
        return true
      }
    }
    return false
  })
}

/**
 * layoutSize returns panel's laid-out width and height in layout units, the
 * units a mod's styles use: window pixels over the panel's UI scale.
 */
function layoutSize(panel: Panel): [number, number] {
  return [
    (panel.actuallayoutwidth ?? 0) / (panel.actualuiscale_x || 1),
    (panel.actuallayoutheight ?? 0) / (panel.actualuiscale_y || 1),
  ]
}

/** Drawing keeps the panels of every mod's tree under one parent. */
export class Drawing {
  /** mods holds each mod's lifetime and drawn nodes; the root's id is empty. */
  private readonly mods = new Map<
    string,
    {
      generation: bigint
      frame: Frame
      followsPlacement: boolean
      nodes: Map<string, Drawn>
    }
  >()

  /** hud is the panel that fills the HUD's frame, once a mod asks for it. */
  private hud: Panel | null = null

  /** routes holds each mod's routes, the value of each by name. */
  private readonly routes = new Map<string, Map<string, string>>()

  /** cues plays each mod's sound cues once and stops them on reset or release. */
  private readonly cues: SoundCues

  /** inputs manages stock Panorama input panels, edits, echoes and wheel input. */
  private readonly inputs: InputControls

  /** timelines holds each mod's timelines and the lifetime they belong to. */
  private readonly timelines = new Map<
    string,
    { generation: bigint; timelines: Timelines }
  >()

  /** paused is whether the last screen found the game paused. */
  private paused = false

  /** clocks runs label clocks and resolves localized label tokens. */
  private readonly clocks: LabelClocks

  /** addons holds the content addon each mod's tree names, by mod. */
  private readonly addons = new Map<string, string>()

  /** chatBox is the game's chat box, once found. */
  private chatBox: Panel | null = null

  /** voices reads who the player hears, once a node follows a voice. */
  private voices: Voices | null = null

  /**
   * gated holds the drawn nodes the player's game shows or hides: those that
   * hide in chat and those that show while a player speaks.
   */
  private gated: Drawn[] = []

  /** following is true while the next read for gated is scheduled. */
  private following = false

  constructor(
    private readonly panorama: Panorama,
    private readonly parent: Panel,
    private readonly press: Press,
    private readonly layouts?: Layouts,
    private readonly change?: Change,
    private readonly menuHost?: MenuHost,
    window?: Window,
  ) {
    // Initialize the menu, document, list, cue, clock and input controllers.
    this.menus = new Menus(panorama, menuHost)
    this.documents = new Documents(panorama, menuHost)
    this.lists = new Lists(window)
    this.cues = new SoundCues(panorama)
    this.clocks = new LabelClocks(
      panorama,
      (what, fn) => this.attempt(what, fn),
      () => [...this.mods.values()].flatMap((each) => [...each.nodes.values()]),
    )
    this.inputs = new InputControls({
      panorama,
      change,
      attempt: (what, fn) => this.attempt(what, fn),
      write: (panel, name, value) => this.write(panel, name, value),
      current: (mod, id, panel) => {
        const drawn = this.current(mod, id, panel)
        if (!drawn) return undefined
        return {
          control: drawn.control,
          slider: drawn.slider,
          disabled: drawn.disabled,
          sound: drawn.sound,
          menuEpoch: drawn.menu?.epoch,
          menuAccepts: !drawn.menu || this.menus.accepts(drawn.menu),
        }
      },
      onFocus: (mod, id, panel, focused) => this.focus(mod, id, panel, focused),
      onSubmit: (mod, id, panel) => this.submit(mod, id, panel),
    })
  }

  private readonly menus: Menus
  private readonly documents: Documents

  /** lists keeps where each list is scrolled to. */
  private readonly lists: Lists

  /** pressed holds the row panels a press is bound to. */
  private readonly pressed = new WeakSet<Panel>()

  /** last is the screen last drawn, which a scrolled list draws again. */
  private last: Screen | null = null

  /** scoreboard takes the game's scoreboard action, including key-up. */
  scoreboard(pressed: boolean): void {
    this.menus.scoreboard(pressed)
  }

  /** refused holds the files the drawing has logged as not loaded. */
  private readonly refused = new Set<string>()

  /** unloaded records that this draw deleted a layout's panel. */
  private unloaded = false

  /** changed records that this draw changed a loaded layout's data or routes. */
  private changed = false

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
    this.notifyUnloading(
      [...this.mods.values()].flatMap((drawn) => [...drawn.nodes.values()]),
    )
    for (const drawn of this.mods.values()) {
      for (const each of drawn.nodes.values()) {
        this.untip(each)
      }
    }
    this.cues.release()
  }

  /** draw makes the panels match screen, keeping each panel whose node stays. */
  draw(screen: Screen | null): void {
    // Keep the screen, which a scroll draws again, and the game's pause,
    // which holds the game-clock timelines.
    this.last = screen
    this.paused = screen?.paused ?? false

    // Delete the trees of mods the screen no longer holds.
    const trees = new Map(
      (screen?.trees ?? []).map((tree) => [tree.mod ?? '', tree]),
    )
    const dropped = [...this.mods].filter(([mod]) => !trees.has(mod))
    this.notifyUnloading(
      dropped.flatMap(([, drawn]) => [...drawn.nodes.values()]),
    )
    for (const [mod, drawn] of dropped) {
      for (const each of drawn.nodes.values()) {
        this.untip(each)
      }
      drawn.nodes.get('')?.panel.DeleteAsync(0)
      this.unloaded ||= [...drawn.nodes.values()].some(
        (each) => each.layout !== null,
      )
      this.mods.delete(mod)
      this.routes.delete(mod)
      this.addons.delete(mod)
      this.lists.drop(mod)
    }

    // A mod gone from the screen stops its sounds and, back, plays only the
    // cues that come after.
    this.cues.prune(trees)
    for (const [mod, kept] of this.timelines) {
      if (!trees.has(mod)) {
        kept.timelines.release()
        this.timelines.delete(mod)
      }
    }

    // Draw each mod's tree.
    for (const [mod, tree] of trees) {
      this.drawTree(mod, tree)
    }

    // Tell the layouts to read again, and let the host bind its keys again
    // once layouts are gone.
    if (this.changed) {
      this.changed = false
      this.panorama.DispatchEvent('PlaySoundEffect', layoutDataChanged)
    }
    if (this.unloaded) {
      this.unloaded = false
      this.layouts?.unloaded()
    }

    // Bind each layout's panels now that its script has read the new data,
    // and show the nodes that follow the chat box or a voice by what the
    // game shows now.
    this.gated = []
    for (const { nodes } of this.mods.values()) {
      for (const each of nodes.values()) {
        each.bindings?.settle()
        if (each.hideInChat || each.speaking) this.gated.push(each)
      }
    }
    this.follow()
    this.menus.finish()
    this.documents.check()
  }

  /**
   * follow shows or hides each gated node: one that hides in chat gives way
   * while the chat box is open, and one that follows a voice shows while its
   * player is heard. It reads again shortly while a node follows a voice, or
   * while one hides in chat and the chat box is found.
   */
  private follow(): void {
    // Nothing gated: nothing to read.
    const gated = this.gated.filter((each) => each.panel.IsValid())
    if (gated.length === 0) return

    // Read the chat box, finding it again once the game rebuilt it, and the
    // voice marks, each only where a node follows it.
    const chat = gated.some((each) => each.hideInChat)
    if (chat && !this.chatBox?.IsValid()) {
      this.chatBox = findChatBox(this.parent)
    }
    const open = chat && (this.chatBox?.BHasClass?.(CHAT_OPEN) ?? false)
    const voice = gated.some((each) => each.speaking !== '')
    const heard = voice
      ? (this.voices ??= new Voices(this.parent)).read(now())
      : nobody
    for (const each of gated) {
      const shown =
        !(each.hideInChat && open) &&
        (each.speaking === '' || heard.has(each.speaking))
      if (each.panel.visible !== shown) each.panel.visible = shown
    }

    // Read again shortly, while there is something to read.
    if (this.following || !this.panorama.Schedule) return
    if (!voice && !this.chatBox) return
    this.following = true
    this.panorama.Schedule(followTick, () => {
      this.following = false
      this.follow()
    })
  }

  /**
   * hudFrame returns the panel that fills the HUD's frame, making it the
   * first time: a pass-through panel with the game's own class for it.
   */
  private hudFrame(): Panel {
    // A frame the game deleted with the HUD is made again.
    if (this.hud?.IsValid()) return this.hud
    const hud = this.panorama.CreatePanel('Panel', this.parent, 'ModlockHud')
    this.hud = hud

    // It passes clicks through and fills the screen, until the game's clamp
    // narrows it to the middle 16:9.
    hud.hittest = false
    hud.AddClass(hudFrameClass)
    hud.style.width = '100%'
    hud.style.height = '100%'
    hud.style.horizontalAlign = 'center'
    return hud
  }

  /**
   * placement reads where the screen laid out each mod whose root follows
   * placement, in layout units from the screen's top left. It reads nothing
   * until the game has laid out the screen and the HUD frame, and skips a
   * measured node until its panel is laid out; of two nodes with one name,
   * the first drawn counts.
   */
  placement(): Map<string, Measured> {
    // Nothing to read before the game sized the screen.
    const measured = new Map<string, Measured>()
    const screen = this.parent
    const [width, height] = layoutSize(screen)
    const origin = screen.GetPositionWithinWindow?.()
    if (!(width > 0 && height > 0) || !origin) return measured

    // Window pixels become layout units by the screen's own scale.
    const scaleX = screen.actualuiscale_x || 1
    const scaleY = screen.actualuiscale_y || 1
    const box = (panel: Panel): Box | null => {
      const at = panel.IsValid() ? panel.GetPositionWithinWindow?.() : null
      if (!at) return null
      const [w, h] = layoutSize(panel)
      return [
        Math.round((at.x - origin.x) / scaleX),
        Math.round((at.y - origin.y) / scaleY),
        Math.round(w),
        Math.round(h),
      ]
    }

    // The HUD's frame is made only once a mod follows placement, and read once
    // the game has laid it out.
    const following = [...this.mods].filter(([, each]) => each.followsPlacement)
    if (following.length === 0) return measured
    const hud = box(this.hudFrame())
    if (!hud || !(hud[2] > 0)) return measured
    for (const [mod, { nodes }] of following) {
      const boxes = new Map<string, Box>()
      for (const each of nodes.values()) {
        if (!each.measure || boxes.has(each.measure)) continue
        const at = box(each.panel)
        if (at) boxes.set(each.measure, at)
      }
      measured.set(mod, {
        screen: [Math.round(width), Math.round(height)],
        hud,
        boxes,
      })
    }
    return measured
  }

  /**
   * scrollLists binds the wheel and the keyboard to each list's panel and a
   * press to each row's, once per panel, and reads the height each list
   * shows. A list whose height changed, or that is not laid out yet, is
   * drawn again shortly; one never laid out is waited on once.
   */
  private scrollLists(
    mod: string,
    lists: string[],
    drawn: Map<string, Drawn>,
  ): void {
    let again = false
    for (const id of lists) {
      const panel = drawn.get(id)?.panel
      if (!panel) continue
      const scroll = this.lists.scroll(mod, id)
      if (scroll.panel !== panel) {
        scroll.panel = panel
        const wheel = (steps: number) => {
          const moved = this.lists.step(mod, id, steps)
          if (moved) this.draw(this.last)
          return moved
        }
        this.panorama.RegisterEventHandler?.('ScrollUp', panel, () => wheel(-1))
        this.panorama.RegisterEventHandler?.('ScrollDown', panel, () =>
          wheel(1),
        )
        this.focusList(mod, id, panel)
      }
      panel.hittest = true
      this.pressRows(mod, id, scroll.slots, drawn)
      const [, height] = layoutSize(panel)
      if (height > 0 && height !== scroll.viewport) {
        scroll.viewport = height
        again = true
      } else if (height <= 0 && !scroll.waited) {
        scroll.waited = true
        again = true
      }
    }
    if (again && this.panorama.Schedule) {
      this.panorama.Schedule(0, () => this.draw(this.last))
    }
  }

  /**
   * focusList lets a list's panel take the keyboard focus, which the game's
   * move events step through the rows and its activate chooses the row
   * focused.
   */
  private focusList(mod: string, id: string, panel: Panel): void {
    // Step the focus a row at a time, and choose the row it rests on.
    const move = (delta: number) => {
      if (this.lists.move(mod, id, delta)) this.draw(this.last)
    }
    panel.SetAcceptsFocus?.(true)
    panel.SetPanelEvent('onmoveup', () => move(-1))
    panel.SetPanelEvent('onmovedown', () => move(1))
    panel.SetPanelEvent('onactivate', () =>
      this.chooseRow(mod, id, this.lists.scroll(mod, id).focus.key),
    )
  }

  /**
   * pressRows binds a press to each drawn row's panel, once per panel: the
   * press focuses the row its panel shows then and chooses it.
   */
  private pressRows(
    mod: string,
    id: string,
    slots: Map<string, string>,
    drawn: Map<string, Drawn>,
  ): void {
    for (const slot of slots.keys()) {
      const panel = drawn.get(slot)?.panel
      if (!panel) continue
      panel.hittest = true
      if (this.pressed.has(panel)) continue
      this.pressed.add(panel)
      panel.SetPanelEvent('onactivate', () => {
        const key = this.lists.focusSlot(mod, id, slot)
        this.chooseRow(mod, id, key)
        this.draw(this.last)
      })
    }
  }

  /** chooseRow tells the mod the player chose the row with key, if any. */
  private chooseRow(mod: string, id: string, key: string): void {
    if (key !== '') this.change?.(mod, id, { case: 'row', value: key })
  }

  /** drawTree draws one mod's nodes from its root down, in its region. */
  private drawTree(mod: string, tree: Tree): void {
    // Index the mod's nodes by id.
    const nodes = new Map(
      (tree.nodes ?? []).map((node) => [node.id ?? '', node]),
    )

    // Draw each list as the panels of the rows it shows.
    const lists = this.lists.expand(mod, nodes)

    // Read the mod's routes; a layout that loads now starts with them all.
    const routes = new Map<string, string>()
    for (const node of nodes.values()) {
      if (node.kind === Kind.ROUTE && isRouteName(node.route ?? '')) {
        routes.set(node.route!, node.data ?? '')
      }
    }
    const sent = this.routes.get(mod) ?? new Map<string, string>()
    this.routes.set(mod, routes)
    this.addons.set(mod, tree.addon ?? '')

    // A clear followed by a redraw can share one sampled screen. Its new
    // generation still replaces the previous layout and its script state.
    // A root moved to another frame hangs from another panel, so it is
    // drawn anew as for a new lifetime.
    const old = this.mods.get(mod)
    const generation = tree.generation ?? 0n
    const root = nodes.get('') ?? { id: '' }
    const frame = root.frame ?? Frame.SCREEN
    const same = old?.generation === generation && old.frame === frame
    if (old && !same) {
      this.notifyUnloading(old.nodes.values())
      for (const each of old.nodes.values()) {
        this.untip(each)
      }
      old.nodes.get('')?.panel.DeleteAsync(0)
      this.unloaded ||= [...old.nodes.values()].some(
        (each) => each.layout !== null,
      )
    }

    // Reuse panels only within the same UI lifetime.
    const previous = same ? old.nodes : new Map<string, Drawn>()
    const drawn = new Map<string, Drawn>()
    const parent = frame === Frame.HUD ? this.hudFrame() : this.parent
    this.drawNode(mod, root, parent, previous, drawn, nodes, tree.region)
    this.scrollLists(mod, lists, drawn)

    // Hand each layout loaded before this draw the routes that changed, an
    // empty value for one the mod no longer sends.
    const changed = [...new Set([...sent.keys(), ...routes.keys()])].filter(
      (name) => sent.get(name) !== routes.get(name),
    )
    for (const [id, each] of drawn) {
      const before = previous.get(id)
      if (
        changed.length !== 0 &&
        before?.loaded &&
        before.panel === each.panel
      ) {
        for (const name of changed) {
          each.panel.SetAttributeString(
            routeAttribute(name),
            routes.get(name) ?? '',
          )
        }
        this.changed = true
      }
    }

    // A node no parent reaches is not drawn; its panel eases out to its exit
    // style, and a child of a panel that also leaves goes with it.
    const gone = [...previous]
      .filter(([id, old]) => !drawn.has(id) && old.panel.IsValid())
      .map(([, old]) => old)
    this.notifyUnloading(gone)
    const leaving = new Set(gone.map((old) => old.panel))
    for (const old of gone) {
      if (leaving.has(old.parent)) {
        this.untip(old)
        this.unloaded ||= old.layout !== null
      } else {
        this.leave(old)
      }
    }
    this.mods.set(mod, {
      generation,
      frame,
      followsPlacement: !!root.followsPlacement,
      nodes: drawn,
    })
    this.cues.sync(mod, generation, root.cues ?? [])
    this.time(mod, generation, root.timelines ?? [])
  }

  /**
   * time runs a mod's timelines. The first screen joins each run at its end,
   * and a new lifetime clears the old one's looks and plays its own runs.
   */
  private time(
    mod: string,
    generation: bigint,
    timelines: readonly Timeline[],
  ): void {
    let kept = this.timelines.get(mod)
    if (kept?.generation !== generation) {
      kept?.timelines.release()
      kept = {
        generation,
        timelines: new Timelines(
          {
            schedule: (seconds, callback) =>
              this.panorama.Schedule?.(seconds, callback),
            now,
            look: (measure) => this.retime(mod, measure),
            play: (sound, seconds) => this.cues.play(mod, sound, seconds),
          },
          kept === undefined,
        ),
      }
      this.timelines.set(mod, kept)
    }
    kept.timelines.pause(this.paused)
    kept.timelines.draw(timelines)
  }

  /**
   * timedOf returns the look the mod's timelines give the nodes of measure
   * over a node's style, keeping, as a hover does, only the properties the
   * panel can lift again.
   */
  private timedOf(
    mod: string,
    measure: string,
    style: Record<string, string>,
    parentFlow: Flow | undefined,
  ): { style: Record<string, string>; classes: string[] } {
    const look =
      measure === '' ? null : this.timelines.get(mod)?.timelines.look(measure)
    return {
      style: layerOf(look?.style, style, parentFlow),
      classes: (look?.classes ?? []).filter(isClassName),
    }
  }

  /**
   * retime paints the look the mod's timelines now give the nodes of
   * measure, a scan of at most a tree's nodes for each step that changes one.
   */
  private retime(mod: string, measure: string): void {
    for (const drawn of this.mods.get(mod)?.nodes.values() ?? []) {
      if (drawn.measure !== measure || !drawn.panel.IsValid()) {
        continue
      }
      const timed = this.timedOf(mod, measure, drawn.style, drawn.parentFlow)
      reclass(
        drawn.panel,
        [...drawn.classes, ...drawn.timedClasses],
        [...drawn.classes, ...timed.classes],
      )
      drawn.timed = timed.style
      drawn.timedClasses = timed.classes
      this.paint(drawn)
    }
  }

  /**
   * notifyUnloading marks each live loaded layout in nodes as unloading and
   * wakes the layout library at once, before DeleteAsync invalidates the
   * panel or its ancestor. ../LayoutUnload.tla checks this lifecycle and
   * names the client behavior it assumes.
   */
  private notifyUnloading(nodes: Iterable<Drawn>): void {
    let marked = false
    for (const each of nodes) {
      if (each.loaded && !each.unloading && each.panel.IsValid()) {
        each.unloading = true
        each.panel.SetAttributeString(layoutUnloadingAttribute, '1')
        marked = true
      }
    }
    if (marked) {
      this.panorama.DispatchEvent('PlaySoundEffect', layoutDataChanged)
    }
  }

  /**
   * delete deletes a drawn node's panel after seconds, and its tooltip, and
   * notes a layout's.
   */
  private delete(drawn: Drawn, seconds = 0): void {
    this.untip(drawn)
    drawn.panel.DeleteAsync(seconds)
    this.unloaded ||= drawn.layout !== null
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
    this.paint(drawn)
    drawn.panel.hittest = false
    this.delete(drawn, drawn.exitSeconds)
  }

  /**
   * current returns the node as last drawn while it still holds panel, which
   * the game still holds.
   */
  private current(mod: string, id: string, panel: Panel): Drawn | undefined {
    const drawn = this.mods.get(mod)?.nodes.get(id)
    return drawn?.panel === panel && panel.IsValid() ? drawn : undefined
  }

  /**
   * paint writes the style the node's panel should hold now, the hover's over
   * the node's while the pointer is over it and an entry's focus ring while it
   * holds the keyboard, returning each property it no longer sets to its
   * resting value.
   */
  private paint(drawn: Drawn): void {
    const target = {
      ...drawn.style,
      ...(drawn.over ? drawn.hover : {}),
      ...(drawn.focused ? entryFocused : {}),
      ...drawn.timed,
      ...drawn.phase,
    }
    for (const name of Object.keys(drawn.written)) {
      if (!(name in target) && name in rest) {
        this.write(drawn.panel, name, rest[name]!)
      }
    }
    for (const [name, value] of Object.entries(target)) {
      if (drawn.written[name] !== value) {
        this.write(drawn.panel, name, value)
      }
    }
    drawn.written = target
  }

  /**
   * point answers the pointer entering or leaving a node's panel: it draws or
   * lifts the hover style, plays the hover sound and shows or hides the
   * tooltip. The node is looked up as last drawn, so the panel's events follow
   * its later changes.
   */
  private point(mod: string, id: string, over: boolean): void {
    // Skip a repeated event and a panel the game has dropped.
    const drawn = this.mods.get(mod)?.nodes.get(id)
    if (!drawn || drawn.over === over || !drawn.panel.IsValid()) {
      return
    }

    // Tick, show the ability's window, the item's shop card or the tooltip,
    // or hide them, then repaint in the new state. The card's second value is
    // the game's default, as its own shop hover sends.
    drawn.over = over
    if (over && drawn.hoverSound) {
      this.panorama.PlaySound?.(drawn.hoverSound)
    }
    if (over) {
      this.tip(drawn)
    } else {
      this.untip(drawn)
    }
    this.paint(drawn)
  }

  /** focus draws or lifts an entry's focus ring as it takes or loses the keyboard. */
  private focus(mod: string, id: string, panel: Panel, focused: boolean): void {
    const drawn = this.current(mod, id, panel)
    if (!drawn) return
    // An entry that lets the keyboard go commits what it shows.
    if (!focused) this.inputs.commit(mod, id, panel)
    if (drawn.focused !== focused) {
      drawn.focused = focused
      this.paint(drawn)
    }
  }

  /**
   * tip shows what a node's panel shows under the pointer: its ability's
   * window, else its item's shop card, else its tooltip.
   */
  private tip(drawn: Drawn): void {
    if (drawn.ability) {
      this.panorama.DispatchEvent(
        'CitadelShowAbilityDetailsTooltip',
        drawn.panel,
        drawn.ability,
        drawn.abilityPlayer,
      )
      drawn.tipped = 'ability'
    } else if (drawn.item) {
      this.panorama.DispatchEvent(
        'CitadelShowModHoverTooltip',
        drawn.panel,
        drawn.item,
        0,
      )
      drawn.tipped = 'item'
    } else if (drawn.tooltip) {
      this.panorama.DispatchEvent(
        'UIShowTextTooltip',
        drawn.panel,
        drawn.tooltip,
      )
      drawn.tipped = 'text'
    }
  }

  /** untip hides the tooltip, shop card or ability window a node's panel shows. */
  private untip(drawn: Drawn): void {
    const tip = drawn.tipped
    drawn.tipped = ''
    if (tip === 'ability') {
      this.panorama.DispatchEvent(
        'CitadelHideAbilityDetailsTooltip',
        drawn.panel,
      )
    } else if (tip === 'item') {
      this.panorama.DispatchEvent('CitadelHideModHoverTooltip', drawn.panel)
    } else if (tip === 'text') {
      this.panorama.DispatchEvent('UIHideTextTooltip', drawn.panel)
    }
  }

  /** settle lifts a new panel's enter style, so it eases to the node's. */
  private settle(mod: string, id: string, panel: Panel): void {
    const drawn = this.current(mod, id, panel)
    if (drawn && !drawn.cycle) {
      drawn.phase = {}
      this.paint(drawn)
    }
  }

  /**
   * swing moves a cycling node to the far end of its cycle on even steps and
   * back on odd ones, until it has swung count times or its panel or cycle
   * changes.
   */
  private swing(
    mod: string,
    id: string,
    panel: Panel,
    key: string,
    step: number,
  ): void {
    // Stop once the node holds another panel or cycle.
    const drawn = this.current(mod, id, panel)
    const cycle = drawn?.cycle
    if (!drawn || cycle?.key !== key) {
      return
    }

    // Swing, and come back for the next step.
    const done = cycle.count !== 0 && step >= cycle.count * 2
    drawn.phase = done || step % 2 === 1 ? {} : cycle.style
    this.paint(drawn)
    if (!done) {
      this.panorama.Schedule?.(cycle.seconds, () =>
        this.swing(mod, id, panel, key, step + 1),
      )
    }
  }

  /**
   * flush commits every gathered edit of mod's interface, so a press that
   * follows reaches the mod after the values the player sees.
   */
  private flush(mod: string): void {
    for (const [id, drawn] of this.mods.get(mod)?.nodes ?? []) {
      this.inputs.commit(mod, id, drawn.panel)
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
    panel: Panel,
    range: Range,
    disabled: boolean,
    surface: Surface | undefined,
  ): RangeControl {
    const control: RangeControl = new RangeControl(
      this.panorama,
      panel,
      range,
      disabled,
      {
        send: (event) =>
          this.change?.(mod, id, { case: 'range', value: event }),
        live: () => this.current(mod, id, panel)?.range === control,
        open: () =>
          !this.menuHost?.stock() && (!surface || this.menus.accepts(surface)),
      },
    )
    return control
  }

  /**
   * imagePath returns an image's path with mod's content addon in place of
   * {addon}, or no image when the path names the addon and none is known.
   */
  private imagePath(mod: string, path: string): string {
    if (!path.includes(addonPlace)) {
      return path
    }
    const addon = this.layouts
      ? this.layouts.addon(mod)
      : this.addons.get(mod) || null
    return addon && isAddonName(addon) ? path.split(addonPlace).join(addon) : ''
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

  /** activate presses a button that is not disabled, playing its sound. */
  private activate(mod: string, id: string, panel: Panel): void {
    // A press counts only on a live, enabled button in an open menu.
    const drawn = this.current(mod, id, panel)
    if (
      !drawn ||
      drawn.disabled ||
      (drawn.menu && !this.menus.accepts(drawn.menu))
    ) {
      return
    }
    if (drawn?.sound) {
      this.panorama.PlaySound?.(drawn.sound)
    }

    // Edits the player typed reach the mod before the press that follows them.
    this.flush(mod)
    this.press(mod, id)
  }

  /**
   * bindLayout binds the named panels of the layout loaded in panel. A bound
   * press counts only while the drawing shows that panel in an open menu,
   * after the edits the player made before it.
   */
  private bindLayout(
    mod: string,
    id: string,
    panel: Panel,
    path: string,
  ): LayoutBindings {
    return new LayoutBindings(
      this.panorama,
      panel,
      `${mod} ${path}`,
      {
        text: (bound, token, variables) =>
          this.clocks.localize(bound, token, variables),
        style: (style) => styleOf(style, false, undefined),
        image: (image) => this.imagePath(mod, image),
        attempt: (what, fn) => this.attempt(what, fn),
      },
      (name) => {
        const drawn = this.current(mod, id, panel)
        if (!drawn || (drawn.menu && !this.menus.accepts(drawn.menu))) return
        this.flush(mod)
        this.press(mod, id, name)
      },
    )
  }

  /**
   * drawNode draws node under parent, then its children in order. A root
   * drawn in a region fills that box instead of the screen.
   */
  private drawNode(
    mod: string,
    node: Node,
    parent: Panel,
    previous: Map<string, Drawn>,
    drawn: Map<string, Drawn>,
    nodes: Map<string, Node>,
    region?: Region,
    parentFlow?: Flow,
    surface?: Surface,
  ): Panel {
    // Resolve the node's id, kind, and the URL and data of its layout.
    const id = node.id ?? ''
    const kind = id === '' ? Kind.PANEL : (node.kind ?? Kind.PANEL)
    const path = node.layout ?? ''
    const layout =
      kind === Kind.LAYOUT && isLayoutPath(path)
        ? (this.layouts?.url(mod, path) ?? null)
        : null
    if (kind === Kind.LAYOUT && !layout) {
      this.refuse(mod, 'layout', path)
    }
    const data = node.data ?? ''
    const sheets =
      id === '' && this.layouts
        ? (node.sheets ?? [])
            .filter(isSheetPath)
            .flatMap((sheet): [string, string][] => {
              const url = this.layouts!.url(mod, sheetLayout(sheet))
              if (url === null) this.refuse(mod, 'style sheet', sheet)
              return url === null ? [] : [[sheet, url]]
            })
        : []
    const sheeted = JSON.stringify(sheets)

    // Resolve its panel type, creation properties, style layers and cycle.
    const {
      spec: { control, type, properties, made },
      look: { style, hover, enter, exit, cycle, exitSeconds },
    } = resolveNode(kind, node, id, region, parentFlow)

    // Find the node's last panel and the style it now wants, with the hover
    // style over it while the pointer stays on it.
    const old = previous.get(id)
    const over = old?.over ?? false
    const timed = this.timedOf(mod, node.measure ?? '', style, parentFlow)
    const target = {
      ...style,
      ...(over ? hover : {}),
      ...timed.style,
      ...old?.phase,
    }

    // Reuse the panel when its type, parent, properties and layout stay and
    // each property it holds that the new style drops has a resting value to
    // return to; or make one.
    let panel = old?.panel
    let written = old?.written ?? {}
    let loaded = old?.loaded ?? false
    let given = old?.data ?? ''
    const kept =
      old &&
      !old.unloading &&
      old.parent === parent &&
      old.made === made &&
      old.layout === layout &&
      old.sheets === sheeted &&
      Object.keys(written).every((name) => name in target || name in rest)
    if (!panel || !kept || !panel.IsValid() || panel.paneltype !== type) {
      if (old?.panel.IsValid()) {
        this.notifyUnloading(subtree(previous, old))
        this.delete(old)
      }
      const name =
        id === '' ? `ModlockUi_${mod.replace(/\W/g, '_')}` : 'ModlockUiNode'
      panel = properties
        ? this.panorama.CreatePanel(type, parent, name, properties)
        : this.panorama.CreatePanel(type, parent, name)
      written = {}
      loaded = false
      given = ''
      if (kind === Kind.BUTTON) {
        const button = panel
        panel.SetPanelEvent('onactivate', () => this.activate(mod, id, button))
      } else if (kind === Kind.MENU_CLOSE) {
        const button = panel
        panel.SetPanelEvent('onactivate', () => {
          const menu = this.current(mod, id, button)?.menu
          if (menu) this.menus.cancel(menu)
        })
      }
      if (control) {
        this.inputs.listen(mod, id, panel, node)
      }
      if (!layout) {
        panel.SetPanelEvent('onmouseover', () => this.point(mod, id, true))
        panel.SetPanelEvent('onmouseout', () => this.point(mod, id, false))
      }
    }

    // Load the node's layout with its data, or hand a loaded layout its new
    // data. A layout whose addon has not mounted yet loads on a later draw.
    if (layout && !loaded) {
      panel.SetAttributeString(layoutModAttribute, mod)
      panel.SetAttributeString(layoutNodeAttribute, id)
      panel.SetAttributeString(layoutDataAttribute, data)
      for (const [name, value] of this.routes.get(mod) ?? []) {
        panel.SetAttributeString(routeAttribute(name), value)
      }
      loaded = panel.BLoadLayout(layout, false, false)
      if (!loaded) {
        this.panorama.Msg(`[Modlock] ${mod} layout ${path} is unavailable`)
      }
    } else if (layout && data !== given) {
      panel.SetAttributeString(layoutDataAttribute, data)
      this.changed = true
    }

    // A loaded layout binds its named panels, finding them again in a new
    // panel.
    const bindings =
      !layout || !loaded
        ? null
        : old?.panel === panel && old.bindings
          ? old.bindings
          : this.bindLayout(mod, id, panel, path)
    bindings?.draw(node.bindings ?? [])

    // A new root loads its sheets; the panels nested for later sheets pass
    // the pointer through and lay the root's children out as the root does.
    const fresh = old?.panel !== panel
    const nested = fresh ? this.loadSheets(mod, panel, sheets) : old.nested
    if (fresh || old.style.flowChildren !== style.flowChildren) {
      for (const each of nested) {
        this.write(each, 'flowChildren', style.flowChildren ?? 'none')
      }
    }

    // Add the node's new classes and its timelines', and remove the ones
    // both dropped.
    const classes = [...new Set(node.classes ?? [])].filter(isClassName)
    reclass(panel, fresh ? [] : [...old.classes, ...old.timedClasses], [
      ...classes,
      ...timed.classes,
    ])

    // A kept panel keeps its phase while its cycle stays, and its pending
    // edit; a new one starts from its enter style.
    const phase =
      !fresh && old.cycle?.key === cycle?.key
        ? old.phase
        : fresh && this.panorama.Schedule
          ? enter
          : {}
    const value = control ? JSON.stringify(node.input?.value) : ''
    const each: Drawn = {
      menu: surface,
      panel,
      parent,
      made,
      style,
      hover,
      phase,
      exit,
      exitSeconds,
      cycle,
      written,
      control,
      slider:
        node.input?.case === 'slider' ? { ...node.input.value } : undefined,
      range: null,
      value,
      over,
      focused: !fresh && old.focused,
      tooltip: node.tooltip ?? '',
      item: node.item ?? 0,
      ability: node.ability ?? 0,
      abilityPlayer: node.abilityPlayer ?? 0,
      tipped: old?.panel === panel ? old.tipped : '',
      sound: soundOf(node.sound),
      hoverSound: soundOf(node.hoverSound),
      disabled:
        (kind === Kind.BUTTON || kind === Kind.INPUT) && !!node.disabled,
      submits: kind === Kind.BUTTON && !!node.submits,
      layout,
      loaded,
      bindings,
      unloading: false,
      data,
      sheets: sheeted,
      nested,
      classes,
      timed: timed.style,
      timedClasses: timed.classes,
      parentFlow,
      clock:
        kind === Kind.LABEL && node.clock
          ? this.clocks.wind(node, fresh ? null : old.clock)
          : null,
      hideInChat: !!node.hideInChat,
      speaking: node.speaking ?? '',
      measure: node.measure ?? '',
    }
    drawn.set(id, each)

    // A kept panel that no longer follows the chat box or a voice shows again.
    const followed = (node: Drawn) => node.hideInChat || node.speaking !== ''
    if (!fresh && followed(old) && !followed(each)) panel.visible = true

    // Write the node's content and the style properties that changed. A
    // layout's own root decides whether it takes the pointer; a node takes it
    // to be pressed, to answer hover, or to scroll.
    if (!layout) {
      panel.hittest =
        kind === Kind.BUTTON ||
        kind === Kind.MENU_CLOSE ||
        kind === Kind.DOCUMENT_OUTPUT ||
        kind === Kind.INPUT ||
        Object.keys(hover).length !== 0 ||
        !!each.tooltip ||
        !!each.item ||
        !!each.ability ||
        !!each.hoverSound ||
        /scroll/.test(style.overflow ?? '')
    }
    if (kind === Kind.BUTTON || kind === Kind.INPUT) {
      panel.enabled = !each.disabled
      if (node.initialFocus && surface) surface.initial = panel
    }
    if (kind === Kind.LABEL) {
      this.clocks.render(panel, node, each.clock)
    } else if (kind === Kind.DOCUMENT_INPUT && node.documentInput) {
      each.form = this.documents.form(
        panel,
        mod,
        id,
        node.documentInput,
        !!node.disabled,
        fresh ? undefined : old.form,
        (form) =>
          this.current(mod, id, panel)?.form === form &&
          (!surface || this.menus.accepts(surface)),
      )
    } else if (kind === Kind.DOCUMENT_OUTPUT) {
      if (panel.text !== (node.documentText ?? ''))
        panel.text = node.documentText ?? ''
    } else if (kind === Kind.IMAGE) {
      panel.SetImage(this.imagePath(mod, node.image ?? ''))
    } else if (node.input?.case === 'range') {
      each.range = fresh || !old.range ? null : old.range
      if (each.range) each.range.draw(node.input.value, each.disabled)
      else
        each.range = this.rangeControl(
          mod,
          id,
          panel,
          node.input.value,
          each.disabled,
          surface,
        )
    } else if (control && (fresh || old.value !== value)) {
      this.inputs.answer(panel, node, each.slider, old?.slider)
    }
    if (
      control === 'textEntry' &&
      (fresh ||
        old.style.color !== style.color ||
        old.style.fontSize !== style.fontSize)
    ) {
      this.inputs.dressPlaceholder(panel, style)
    }
    this.paint(each)
    if (
      (each.tipped === 'text' && !each.tooltip) ||
      (each.tipped === 'item' && each.item !== old?.item) ||
      (each.tipped === 'ability' &&
        (each.ability !== old?.ability ||
          each.abilityPlayer !== old.abilityPlayer))
    ) {
      // What changed under the pointer shows at once.
      this.untip(each)
      if (each.over) {
        this.tip(each)
      }
    }

    // A new panel eases from its enter style on the next frame, and a new
    // cycle starts swinging.
    const shown = panel
    if (fresh && Object.keys(enter).length !== 0) {
      this.panorama.Schedule?.(0, () => this.settle(mod, id, shown))
    }
    if (cycle && (fresh || old.cycle?.key !== cycle.key)) {
      this.panorama.Schedule?.(0, () =>
        this.swing(mod, id, shown, cycle.key, 0),
      )
    }

    // Draw each child once, in order; a child seen before would make a cycle.
    // A layout's panels come from its file, not from the tree, and a root's
    // children hang from the panel of its last sheet.
    const menu =
      kind === Kind.MENU && node.menu && !surface
        ? this.menus.mount(
            mod,
            id,
            panel,
            node.menu,
            style.flowChildren ?? 'none',
          )
        : undefined
    if (menu) menu.dismiss = () => this.documents.dismiss(menu.content)
    const holder = menu?.content ?? nested[nested.length - 1] ?? panel
    let last: Panel | undefined
    for (const child of kind === Kind.LAYOUT ||
    kind === Kind.DOCUMENT_INPUT ||
    kind === Kind.DOCUMENT_OUTPUT
      ? []
      : (node.children ?? [])) {
      const childNode = nodes.get(child)
      if (!childNode || drawn.has(child) || child === '') {
        continue
      }
      const childPanel = this.drawNode(
        mod,
        childNode,
        holder,
        previous,
        drawn,
        nodes,
        undefined,
        node.style?.flow,
        menu ?? surface,
      )
      if (last) {
        holder.MoveChildAfter(childPanel, last)
      } else if (holder.GetChild(0) && holder.GetChild(0) !== childPanel) {
        holder.MoveChildBefore(childPanel, holder.GetChild(0)!)
      }
      last = childPanel
    }
    return panel
  }

  /**
   * refuse logs once that the host gave mod's file at path, of the given kind,
   * no URL, so the panel draws empty.
   */
  private refuse(mod: string, kind: string, path: string): void {
    const file = `${mod}/${path}`
    if (this.refused.has(file)) return
    this.refused.add(file)
    this.panorama.Msg(`[Modlock] ${mod} ${kind} ${path} has no content to load`)
  }

  /**
   * loadSheets loads each of a new root's sheets, given as its path and its
   * layout's URL: the first into the root's panel, each later one into a
   * panel nested in the one before. It returns the nested panels. A sheet the
   * game cannot load leaves the panels drawn with their own styles.
   */
  private loadSheets(
    mod: string,
    root: Panel,
    sheets: readonly (readonly [string, string])[],
  ): Panel[] {
    const nested: Panel[] = []
    let into = root
    for (const [index, [path, url]] of sheets.entries()) {
      if (index !== 0) {
        into = this.panorama.CreatePanel('Panel', into, 'ModlockUiSheet')
        nested.push(into)
      }
      if (!into.BLoadLayout(url, false, false)) {
        this.panorama.Msg(`[Modlock] ${mod} style sheet ${path} is unavailable`)
      }
      if (into !== root) {
        into.hittest = false
        this.write(into, 'width', '100%')
        this.write(into, 'height', '100%')
      }
    }
    return nested
  }

  /** write sets one style property; a refused property leaves the rest drawn. */
  private write(panel: Panel, name: string, value: string): void {
    this.attempt(`set the style ${name}`, () => {
      panel.style[name] = value
    })
  }

  /**
   * attempt returns what fn returns, or undefined when the game refuses it,
   * logging each refused kind of call once, so one refused call leaves the
   * rest of the screen drawn.
   */
  private attempt<T>(what: string, fn: () => T): T | undefined {
    try {
      return fn()
    } catch (error) {
      if (!refused.has(what)) {
        refused.add(what)
        this.panorama.Msg(
          `[Modlock] the game refused to ${what}: ${String(error)}`,
        )
      }
      return undefined
    }
  }
}

/** refused holds the kinds of call the game refused, each logged once. */
const refused = new Set<string>()
