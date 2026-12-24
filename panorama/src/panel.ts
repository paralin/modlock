// The one declaration of the game's panels and script API. The game, the
// browser preview and the tests each give the renderer a Panorama of this
// shape, and every narrower view of a game panel is built from PanelTree.

/** PanelTree is how a view P of a game panel reads and walks the interface. */
export interface PanelTree<P> {
  readonly id: string
  readonly paneltype: string
  readonly style: Record<string, string | null>
  IsValid(): boolean
  GetParent(): P | null
  GetChildCount(): number
  GetChild(index: number): P | null
  FindChild(id: string): P | null
  FindChildTraverse(id: string): P | null
  FindChildrenWithClassTraverse(name: string): P[]
  BHasClass(name: string): boolean
  MoveChildBefore(child: P, before: P): void
  SetPanelEvent(event: string, handler: () => void): void
  DeleteAsync(seconds: number): void
}

/** Panel is the part of a game panel the drawing uses. */
export interface Panel
  extends
    Pick<
      PanelTree<Panel>,
      | 'id'
      | 'paneltype'
      | 'style'
      | 'IsValid'
      | 'GetChild'
      | 'FindChildTraverse'
      | 'MoveChildBefore'
      | 'SetPanelEvent'
      | 'DeleteAsync'
    >,
    Partial<
      Pick<
        PanelTree<Panel>,
        'GetParent' | 'BHasClass' | 'FindChildrenWithClassTraverse'
      >
    > {
  hittest: boolean
  enabled: boolean
  text: string
  /** value is a native slider's position from 0 to 1. */
  value: number
  /** checked reports whether a toggle button is checked. */
  checked: boolean
  visible: boolean
  /**
   * actuallayoutwidth and actuallayoutheight are the laid-out size in window
   * pixels, which equal layout units only where the UI scale is 1.
   */
  readonly actuallayoutwidth?: number
  readonly actuallayoutheight?: number
  /** actualuiscale_x and actualuiscale_y are window pixels per layout unit. */
  readonly actualuiscale_x?: number
  readonly actualuiscale_y?: number
  /** GetPositionWithinWindow returns the panel's origin in window pixels. */
  GetPositionWithinWindow?(): { x: number; y: number }
  BHasKeyFocus?(): boolean
  BHasDescendantKeyFocus?(): boolean
  SetFocus?(): void
  /** SetAcceptsFocus lets a panel made without acceptsfocus take the focus. */
  SetAcceptsFocus?(accepts: boolean): void
  MoveChildAfter(child: Panel, after: Panel): void
  SetImage(path: string): void
  SetAttributeString(name: string, value: string): void
  AddClass(name: string): void
  RemoveClass(name: string): void
  BLoadLayout(
    path: string,
    overrideExisting: boolean,
    partial: boolean,
  ): boolean
  /**
   * WhenLoaded runs run once the layout this panel loads has built its panels
   * and run its scripts. A host whose BLoadLayout returns after that lacks it.
   */
  WhenLoaded?(run: () => void): void
  SetDialogVariable(name: string, value: string): void
  /** AddOption, SetSelected and GetSelected hold a dropdown's options. */
  AddOption(option: Panel): void
  SetSelected(id: string): void
  GetSelected(): Panel | null
}

/** GuardPanel is the part of a stock HUD panel the guard and the display use. */
export interface GuardPanel extends Omit<
  PanelTree<GuardPanel>,
  'MoveChildBefore'
> {
  visible: boolean
  hittest: boolean
  GetAttributeString(name: string, fallback: string): string
  SetAttributeString(name: string, value: string): void
  SetImage(path: string): void
  ClearPanelEvent(event: string): void
}

/**
 * Panorama is the part of the game's script API the drawing uses. A host
 * without sound, a pointer, timers or game text leaves those calls out.
 */
export interface Panorama {
  /**
   * CreatePanel takes the properties a panel is made with only when there are
   * some, since the game refuses an undefined argument.
   */
  CreatePanel(
    type: string,
    parent: Panel,
    id: string,
    properties?: Record<string, string>,
  ): Panel
  DispatchEvent(event: string, ...values: unknown[]): void
  Msg(...values: unknown[]): void
  /** PlaySound plays a sound event and returns what StopSound stops, if anything. */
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

/** refused holds the kinds of call the game refused, each logged once. */
const refused = new Set<string>()

/**
 * attempt returns what fn returns, or undefined when the game refuses it,
 * logging each refused kind of call once, so one refused call leaves the
 * rest of the screen drawn.
 */
export function attempt<T>(
  panorama: Pick<Panorama, 'Msg'>,
  what: string,
  fn: () => T,
): T | undefined {
  try {
    return fn()
  } catch (error) {
    if (!refused.has(what)) {
      refused.add(what)
      panorama.Msg(`[Modlock] the game refused to ${what}: ${String(error)}`)
    }
    return undefined
  }
}

/** Box is a panel's bounds in layout units: x, y, width and height. */
export type Box = readonly [number, number, number, number]

/** childrenOf returns panel's children in order. */
export function childrenOf<P>(
  panel: Pick<PanelTree<P>, 'GetChildCount' | 'GetChild'>,
): P[] {
  const list: P[] = []
  for (let at = 0; at < panel.GetChildCount(); at++) {
    const child = panel.GetChild(at)
    if (child) list.push(child)
  }
  return list
}

/** topOf returns the root of the interface panel sits in. */
export function topOf<P extends { GetParent?(): P | null }>(panel: P): P {
  let top = panel
  for (let up = top.GetParent?.(); up; up = up.GetParent?.()) top = up
  return top
}

/**
 * layoutSize returns panel's laid-out width and height in layout units, the
 * units a mod's styles use: window pixels over the panel's UI scale.
 */
export function layoutSize(panel: Panel): [number, number] {
  return [
    (panel.actuallayoutwidth ?? 0) / (panel.actualuiscale_x || 1),
    (panel.actuallayoutheight ?? 0) / (panel.actualuiscale_y || 1),
  ]
}

/** pointerShare returns the pointer's share of panel's width, or null unknown. */
export function pointerShare(panorama: Panorama, panel: Panel): number | null {
  // The pointer, the origin and the width are all window pixels.
  const mouse = panorama.MousePosition?.()
  const origin = panel.GetPositionWithinWindow?.()
  const width = panel.actuallayoutwidth ?? 0
  if (!mouse || !origin || !(width > 0) || !Number.isFinite(mouse.x)) {
    return null
  }
  return Math.min(1, Math.max(0, (mouse.x - origin.x) / width))
}
