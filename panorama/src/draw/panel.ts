// The parts of the game's panels and script API a drawing of mod interfaces
// uses. A host hands the drawing its own, so the drawing runs in the game and
// on the browser's stand-in alike.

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
