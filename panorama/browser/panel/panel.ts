import type { Panel } from '../../src/draw.js'
import { backgroundSize, imagePath } from '../style/image.js'
import { keepSheets } from '../style/loaded-sheets.js'
import { camel } from '../style/names.js'
import { takePadding } from '../style/padding.js'
import { setPaint } from '../style/paint.js'
import { PanelStyle } from '../style/panel-style.js'
import { bubble } from './bubble.js'
import {
  bound,
  increment,
  isNumberField,
  numberField,
  setBound,
  setIncrement,
} from './controls.js'
import { LabelText } from './label-text.js'

/** mouse is the last pointer position in window pixels, as Panorama reports it. */
export const mouse = { x: 0, y: 0 }

/**
 * PanelPage is what a panel asks of the page it is on, since it reaches past
 * the panel: the page's own input, the menus open over it, and the layouts
 * its panels load. dom.ts gives it.
 */
export interface PanelPage {
  /** watch starts listening to the page's own input, once. */
  watch(): void
  /** dismissMenus closes every open context menu, and reports whether any was. */
  dismissMenus(): boolean
  /** menuContents is the panel an open context menu's script fills. */
  menuContents(menu: DomPanel): DomPanel | null
  /** loadLayout loads the layout at url into panel, if the page serves it. */
  loadLayout(panel: DomPanel, url: string): boolean
  /** loadSnippet loads a snippet of the nearest layout into panel. */
  loadSnippet(panel: DomPanel, name: string): boolean
}

let page: PanelPage

/** setPage gives the panels their page. It comes before the first panel. */
export function setPage(given: PanelPage): void {
  page = given
}

/**
 * DomPanel stands in for a Panorama panel with one HTML element, so a mod's
 * interface renders in a browser for layout work. It approximates Panorama
 * layout with the CSS in panels.css, which the page must link: children
 * overlap unless the panel flows them down or right, and fill-parent-flow
 * takes the remaining space. Text draws in the faces the page links, the
 * game's own when it runs beside an install, and engine-only styles are
 * approximate.
 * A layout it loads draws its panels, their classes and inline styles,
 * applies its style sheets to the panel it loads into and that panel's
 * subtree, and runs its scripts with that panel as their context; the
 * installed game remains the reference.
 */
export class DomPanel implements Panel {
  /** of returns the stand-in panel an element belongs to, if any. */
  static of(element: Element | null | undefined): DomPanel | null {
    return (element as (Element & { panel?: DomPanel }) | null)?.panel ?? null
  }

  /** at returns the panel an element belongs to, or the nearest one above it. */
  static at(element: Element | null): DomPanel | null {
    for (let each = element; each; each = each.parentElement) {
      const panel = DomPanel.of(each)
      if (panel) return panel
    }
    return null
  }

  readonly element: HTMLElement
  /** style takes the styles code and the layout set, which win over sheets. */
  readonly style: Record<string, string>
  private readonly handlers = new Map<
    string,
    (...args: unknown[]) => boolean | void
  >()
  private readonly attributes = new Map<string, string>()
  /** slots holds the class SwitchClass last set in each named slot. */
  private readonly slots = new Map<string, string>()
  /** layoutfile is the layout this panel last loaded, as Panorama reports it. */
  layoutfile = ''
  private valid = true
  private accepts = false
  private draggable = false
  /** options holds a dropdown's option panels by id. */
  private readonly options = new Map<string, DomPanel>()
  /** panelData is the object Data returns, kept for the panel's lifetime. */
  private readonly panelData: Record<string, unknown> = {}
  /** label is this panel's text and dialog variables. */
  private readonly label: LabelText
  private steam = ''
  /** hero holds the hero a hero image shows, and the look of its picture. */
  private readonly hero: { id?: number; name?: string; look?: string } = {}
  /** picture is the page path of the image the panel shows, or empty. */
  private picture = ''
  /** loaded is the picture whose size the panel has, or empty. */
  private loaded = ''
  /** fill is the scaling the panel's image was given, if any. */
  private fill?: string
  /** caption is a text button's inner label, which holds its text. */
  private readonly caption?: DomPanel

  constructor(
    readonly paneltype: string,
    readonly id: string,
    host?: HTMLElement,
  ) {
    // Mount the element with its panel classes and a back reference.
    this.element = host ?? document.createElement('div')
    this.element.classList.add('p', `p-${paneltype}`, 'flow-none')

    // A sheet's rule for images styles the pictures in a label too.
    if (paneltype === 'InlineImage') this.element.classList.add('p-Image')
    if (id) this.element.dataset.id = id
    ;(this.element as HTMLElement & { panel?: DomPanel }).panel = this
    this.style = new PanelStyle(this.element).written
    this.label = new LabelText(this.element, (source) => {
      const image = new DomPanel('InlineImage', '')
      image.SetImage(source)
      return image.element
    })
    page.watch()
    this.listen()

    // A text button draws its text in an inner label at the top left of its
    // content box, as in Panorama, where the button's own text-align and width
    // leave the label where it is.
    if (paneltype === 'TextButton') {
      this.caption = new DomPanel('Label', '')
      this.caption.SetParent(this)
    }
  }

  /**
   * listen runs this panel's handlers for native activation, context menu,
   * hover, focus and wheel events, from their DOM equivalents.
   */
  private listen(): void {
    // The pointer's presses and wheel take part in the page's own handling.
    this.element.addEventListener('click', (event) => this.clicked(event))
    this.element.addEventListener('contextmenu', (event) =>
      this.rightClicked(event),
    )
    this.element.addEventListener('wheel', (event) => this.wheeled(event), {
      passive: false,
    })

    // A form element's edits arrive as the event its panel type raises.
    const edited =
      this.paneltype === 'Slider' || this.paneltype === 'NumberEntry'
        ? 'onvaluechanged'
        : 'ontextentrychange'
    for (const [event, panelEvent] of [
      ['input', edited],
      ['change', 'oninputsubmit'],
      ['mouseenter', 'onmouseover'],
      ['mouseleave', 'onmouseout'],
      ['focus', 'onfocus'],
      ['blur', 'onblur'],
    ] as const) {
      this.element.addEventListener(event, () =>
        this.handlers.get(panelEvent)?.(),
      )
    }
  }

  /** clicked activates the innermost panel that takes a click. */
  private clicked(event: MouseEvent): void {
    // A toggle takes every click.
    if (!this.enabled) return
    if (this.paneltype === 'ToggleButton') {
      this.checked = !this.checked
      event.stopPropagation()
    }

    // Any other panel takes one it has a handler for.
    const activate = this.handlers.get('onactivate')
    if (activate) {
      event.stopPropagation()
      activate()
    }
  }

  /**
   * rightClicked runs oncontextmenu on the innermost enabled panel that has
   * one, with no arguments, as a click runs onactivate, and keeps the
   * browser's menu from showing. Creating a ContextMenuScript is separate: a
   * handler may do it, and so may any other code.
   */
  private rightClicked(event: MouseEvent): void {
    // The innermost panel under the pointer looks for the handler.
    if (targetPanel(event.target) !== this) return
    const claim = () => {
      event.preventDefault()
      event.stopPropagation()
    }

    // A menu is already up. This right click only closes it: it does not
    // open another, and the browser's menu stays hidden.
    if (page.dismissMenus()) {
      claim()
      return
    }

    // A number entry's text field keeps the browser's paste menu. Its
    // + and - buttons still run the entry's oncontextmenu.
    if (!isNumberField(event.target)) this.bubble('oncontextmenu', claim)
  }

  /** wheeled gives the wheel to the enabled control under the pointer. */
  private wheeled(event: WheelEvent): void {
    // Put the pointer where the handler reads it.
    if (!this.enabled || event.deltaY === 0) return
    mouse.x = event.clientX
    mouse.y = event.clientY

    // Keep the page from scrolling where a handler took the step.
    const step = event.deltaY < 0 ? 'ScrollUp' : 'ScrollDown'
    if (this.handlers.get(step)?.()) {
      event.preventDefault()
      event.stopPropagation()
    }
  }

  // Panorama reports a panel's laid-out size in window pixels, the units of
  // its position within the window and of the pointer.
  get actuallayoutwidth(): number {
    return this.element.getBoundingClientRect().width
  }

  get actuallayoutheight(): number {
    return this.element.getBoundingClientRect().height
  }

  get actualuiscale_x(): number {
    return this.element.getBoundingClientRect().width / this.element.offsetWidth
  }

  get actualuiscale_y(): number {
    return (
      this.element.getBoundingClientRect().height / this.element.offsetHeight
    )
  }

  get actualxoffset(): number {
    return this.element.offsetLeft
  }

  get actualyoffset(): number {
    return this.element.offsetTop
  }

  GetPositionWithinWindow(): { x: number; y: number } {
    const bounds = this.element.getBoundingClientRect()
    return { x: bounds.x, y: bounds.y }
  }

  get text(): string {
    if (this.caption) return this.caption.text
    if (this.element instanceof HTMLInputElement) return this.element.value
    // A number entry's text is what its field shows, without its buttons.
    if (this.paneltype === 'NumberEntry' && this.field !== null)
      return this.field.value
    return this.label.text
  }
  set text(value: string) {
    if (this.caption) this.caption.text = value
    else if (this.element instanceof HTMLInputElement)
      this.element.value = value
    else this.label.text = value
  }

  get html(): boolean {
    return this.label.html
  }
  set html(value: boolean) {
    this.label.html = value
  }

  get steamid(): string {
    return this.steam
  }
  set steamid(value: string) {
    // The preview has no Steam pictures or names, so the account id stands
    // in on avatar and user-name panels, as a hero id does on a hero image.
    this.steam = String(value)
    this.element.dataset.account = this.steam
  }

  /**
   * SetHeroID sets the hero a hero image shows, by the picture the game has of
   * it, or by its name or id where the page has no install to read one from.
   */
  SetHeroID(id: number) {
    this.hero.id = Math.trunc(Number(id) || 0)
    this.showHero()
  }

  get heroid(): number {
    return this.hero.id ?? 0
  }
  set heroid(value: number) {
    this.SetHeroID(value)
  }

  /** heroname is the hero's name, which the stand-in shows over its id. */
  get heroname(): string {
    return this.hero.name ?? ''
  }
  set heroname(value: string) {
    this.hero.name = String(value)
    this.showHero()
  }

  get heroimagestyle(): string {
    return this.hero.look ?? 'icon'
  }
  set heroimagestyle(value: string) {
    this.hero.look = value
    this.showHero()
  }

  /**
   * showHero shows the hero's picture, and until it loads the hero's name,
   * else its id.
   */
  private showHero() {
    // Ask for the picture first, which says whether it already shows.
    const { id, name } = this.hero
    if (id !== undefined) this.SetImage(`/heroes/${id}/${this.heroimagestyle}`)
    const label = name || (id === undefined ? '' : `hero ${id}`)
    const shown = this.picture !== '' && this.picture === this.loaded
    if (label && !shown) this.element.dataset.hero = label
    else delete this.element.dataset.hero
  }

  // A number entry's field is the input inside its wrapper.
  private get field(): HTMLInputElement | null {
    if (this.element instanceof HTMLInputElement) return this.element
    return this.paneltype === 'NumberEntry' ? numberField(this.element) : null
  }

  get value(): number {
    const field = this.field
    if (field === null) return 0
    const typed = field.value.trim()
    return typed === '' ? 0 : Number(typed)
  }
  set value(value: number) {
    const field = this.field
    if (field !== null) field.value = String(value)
  }

  // A slider or number entry's bounds and step are its form element's.
  get min(): number {
    return this.field ? bound(this.field, 'min') : 0
  }
  set min(value: number) {
    if (this.field) setBound(this.field, 'min', value)
  }

  get max(): number {
    return this.field ? bound(this.field, 'max') : 0
  }
  set max(value: number) {
    if (this.field) setBound(this.field, 'max', value)
  }

  get increment(): number {
    return this.field ? increment(this.field) : 0
  }
  set increment(value: number) {
    if (this.field) setIncrement(this.field, value)
  }

  get checked(): boolean {
    return this.element.getAttribute('aria-pressed') === 'true'
  }
  set checked(value: boolean) {
    this.element.setAttribute('aria-pressed', String(value))
  }

  /** SetDialogVariable keeps a string for Localize and {s:name} places. */
  SetDialogVariable(name: string, value: string) {
    this.label.setVariable(name, value)
  }

  /** SetDialogVariableInt keeps an integer for {d:name} places. */
  SetDialogVariableInt(name: string, value: number) {
    this.label.setVariable(name, Math.trunc(value))
  }

  /** SetDialogVariableFloat keeps a number for {f:name} places. */
  SetDialogVariableFloat(name: string, value: number) {
    this.label.setVariable(name, value)
  }

  /**
   * localize returns what the page shows for a localization token on this
   * panel: the game's text where the page has it, with its places filled, or
   * else the token.
   */
  localize(token: string): string {
    return this.label.localize(token)
  }

  /**
   * Data returns a persistent object for this panel, as Panorama's Data
   * does: the same object each call, so a script can hang its own fields
   * on it.
   */
  Data(): Record<string, unknown> {
    return this.panelData
  }

  /** AddOption makes a label panel one of a dropdown's options. */
  AddOption(option: DomPanel) {
    if (!(this.element instanceof HTMLSelectElement)) return
    option.element.remove()
    this.options.set(option.id, option)
    this.element.append(new Option(option.text, option.id))
  }

  SetSelected(id: string) {
    if (this.element instanceof HTMLSelectElement) this.element.value = id
  }

  GetSelected(): DomPanel | null {
    return this.element instanceof HTMLSelectElement
      ? (this.options.get(this.element.value) ?? null)
      : null
  }

  get visible(): boolean {
    return !this.element.hasAttribute('data-hidden')
  }
  set visible(value: boolean) {
    this.element.toggleAttribute('data-hidden', !value)
  }

  get hittest(): boolean {
    return !this.element.classList.contains('no-hit')
  }
  set hittest(value: boolean) {
    this.element.classList.toggle('no-hit', !value)
  }

  get hittestchildren(): boolean {
    return !this.element.classList.contains('no-hit-children')
  }
  set hittestchildren(value: boolean) {
    this.element.classList.toggle('no-hit-children', !value)
  }

  get enabled(): boolean {
    return !this.element.classList.contains('disabled')
  }
  set enabled(value: boolean) {
    this.element.classList.toggle('disabled', !value)
  }

  IsValid() {
    return this.valid
  }

  DeleteAsync(seconds = 0) {
    const remove = () => {
      this.valid = false
      this.element.remove()
    }
    if (seconds <= 0) remove()
    else setTimeout(remove, seconds * 1000)
  }

  SetAcceptsFocus(accepts: boolean) {
    this.accepts = accepts
    if (accepts) this.element.tabIndex = 0
    else this.element.removeAttribute('tabindex')
  }

  SetFocus() {
    // Accepting focus only puts the panel in the tab order. SetFocus still
    // focuses one that does not, which is how a menu focuses a child.
    if (!this.accepts) this.element.tabIndex = -1
    this.element.focus()
    return true
  }

  BHasKeyFocus() {
    return document.activeElement === this.element
  }

  GetParent(): DomPanel | null {
    // A picture in a label's text may lie in an element of the label's markup.
    return DomPanel.of(this.element.parentElement?.closest('.p'))
  }

  GetChildCount() {
    return this.element.children.length
  }

  GetChild(index: number): DomPanel | null {
    return DomPanel.of(this.element.children[index])
  }

  /** Children returns the panel's children, in order, as a new array. */
  Children(): DomPanel[] {
    return [...this.element.children].flatMap((element) => {
      const child = DomPanel.of(element)
      return child ? [child] : []
    })
  }

  RemoveAndDeleteChildren() {
    for (const child of this.Children()) child.DeleteAsync(0)
  }

  FindChild(id: string): DomPanel | null {
    return this.Children().find((child) => child.id === id) ?? null
  }

  FindChildTraverse(id: string): DomPanel | null {
    return DomPanel.of(
      this.element.querySelector(`[data-id="${CSS.escape(id)}"]`),
    )
  }

  /**
   * GetContentsPanel returns the Contents panel of a ContextMenuScript,
   * which a script fills with rows, or null for any other panel.
   */
  GetContentsPanel(): DomPanel | null {
    return page.menuContents(this)
  }

  ClearPanelEvent(event: string) {
    this.handlers.delete(event)
  }

  ScrollToBottom() {
    this.element.scrollTop = this.element.scrollHeight
  }

  SetParent(parent: DomPanel) {
    parent.element.append(this.element)
    takePadding(this.element)
  }

  // Moving an element ends its running transitions, even to where it already
  // stands. The game's panels keep theirs, so a child in place stays put.
  MoveChildBefore(child: DomPanel, before: DomPanel) {
    if (child.element.nextSibling === before.element) return
    this.element.insertBefore(child.element, before.element)
    takePadding(child.element)
  }

  MoveChildAfter(child: DomPanel, after: DomPanel) {
    if (after.element.nextSibling === child.element) return
    after.element.after(child.element)
    takePadding(child.element)
  }

  AddClass(name: string) {
    this.element.classList.add(name)
  }

  RemoveClass(name: string) {
    this.element.classList.remove(name)
  }

  BHasClass(name: string) {
    return this.element.classList.contains(name)
  }

  SetHasClass(name: string, on: boolean) {
    this.element.classList.toggle(name, on)
  }

  ToggleClass(name: string) {
    this.element.classList.toggle(name)
  }

  /**
   * SwitchClass puts name in a named slot, removing the class that slot
   * previously held, as Panorama does for turn-type and hero classes.
   */
  SwitchClass(slot: string, name: string) {
    // Swap the slot's previous class for name.
    const previous = this.slots.get(slot)
    if (previous === name) return
    if (previous) this.RemoveClass(previous)
    if (name) this.AddClass(name)
    this.slots.set(slot, name)
  }

  /** SetDraggable sets whether a press and move on this panel drags it. */
  SetDraggable(on: boolean) {
    this.draggable = on
  }

  IsDraggable() {
    return this.draggable
  }

  /**
   * bubble runs the handler for event of the innermost enabled panel at or
   * above this one, as bubble describes, and reports whether one ran.
   */
  bubble(event: string, claim?: () => void): boolean {
    return bubble<DomPanel>(
      this,
      {
        parent: (panel) => panel.GetParent(),
        enabled: (panel) => panel.enabled,
        handler: (panel) => panel.handlers.get(event),
      },
      claim,
    )
  }

  /**
   * fire runs this panel's handler for a panel event, then each handler
   * above it, until one returns true, passing each its own panel and then
   * values. DragEnter, DragLeave and DragDrop are the exception: the game
   * passes every handler the innermost panel under the pointer, which is this
   * panel, rather than the panel that registered the handler. It reports
   * whether a handler took the event. A handler that throws passes the event
   * on.
   */
  fire(event: string, ...values: unknown[]): boolean {
    const first =
      event === 'DragEnter' || event === 'DragLeave' || event === 'DragDrop'
        ? this
        : undefined
    for (const panel of this.ancestors()) {
      const handler = panel.handlers.get(event)
      if (!handler) continue
      try {
        if (handler(first ?? panel, ...values) === true) return true
      } catch (error: unknown) {
        console.debug(`${event} handler:`, error)
      }
    }
    return false
  }

  SetPanelEvent(
    event: string,
    handler: (...args: unknown[]) => boolean | void,
  ) {
    this.handlers.set(event, handler)
  }

  ClearPropertyFromCode(name: string) {
    delete this.style[camel(name)]
  }

  SetAttributeString(name: string, value: string) {
    this.attributes.set(name, value)
  }

  GetAttributeString(name: string, fallback: string) {
    return this.attributes.get(name) ?? fallback
  }

  SetAttributeInt(name: string, value: number) {
    this.attributes.set(name, String(Math.trunc(value)))
  }

  GetAttributeInt(name: string, fallback: number) {
    const stored = this.attributes.get(name)
    if (stored === undefined || stored === '') return fallback
    const value = Number(stored)
    return Number.isFinite(value) ? Math.trunc(value) : fallback
  }

  // The page shows no web page in a panel, so an HTML panel stays empty.
  SetURL(_url: string) {}

  SetImage(path: string) {
    // Show the picture once it loads, scaled to the panel unless told how.
    const picture = imagePath(path)
    if (picture === this.picture) return
    this.picture = picture
    if (!picture) {
      this.loaded = ''
      this.element.style.removeProperty('--picture-width')
      this.element.style.removeProperty('--picture-height')
      this.element.style.removeProperty('--picture-ratio')
      setPaint(this.element, 'backgroundImage', '')
      return
    }
    this.scaling ??=
      this.paneltype === 'CitadelHeroImage' || this.paneltype === 'InlineImage'
        ? 'stretch-to-fit-preserve-aspect'
        : 'stretch'

    // Give a panel with no size of its own the picture's.
    const image = new Image()
    image.addEventListener('load', () => {
      // A picture asked for since then has replaced this one.
      if (this.picture !== picture) return
      this.loaded = picture
      const { style, dataset } = this.element
      const { naturalWidth: width, naturalHeight: height } = image
      delete dataset.hero
      style.setProperty('--picture-width', `${width}px`)
      style.setProperty('--picture-height', `${height}px`)
      style.setProperty('--picture-ratio', `${width} / ${height}`)
    })
    image.src = picture
    setPaint(this.element, 'backgroundImage', picture)
  }

  /** scaling is how an image fills its panel, as its attribute names it. */
  get scaling(): string | undefined {
    return this.fill
  }
  set scaling(value: string | undefined) {
    this.fill = value
    setPaint(this.element, 'backgroundSize', backgroundSize(value ?? ''))
    setPaint(this.element, 'backgroundPosition', '50% 50%')
    setPaint(this.element, 'backgroundRepeat', 'no-repeat')
  }

  /**
   * BLoadLayout loads a layout into this panel, as Panorama does: the
   * layout's top panel describes this one and its children become this
   * panel's, though a style the drawing already gave this panel stays. Its
   * scripts run once its panels are built, and its event attributes bind in
   * their scope. It takes a page path such as /layout/mod/board.xml or the
   * game path the page serves it at, loads in the background, and refuses
   * any other path, which a browser cannot read.
   */
  BLoadLayout(url: string, _overrideExisting?: boolean, _partial?: boolean) {
    return page.loadLayout(this, url)
  }

  /**
   * BLoadLayoutSnippet loads the named snippet of the nearest layout loaded
   * into this panel or one above it, as Panorama does: the snippet's top
   * panel describes this one and its children become this panel's, and its
   * event attributes bind in that layout's scope. It returns whether the
   * snippet was found.
   */
  BLoadLayoutSnippet(name: string): boolean {
    return page.loadSnippet(this, name)
  }

  /** applyStyle writes each property in patch onto this panel's style. */
  applyStyle(patch: Readonly<Record<string, string>>): void {
    for (const [name, value] of Object.entries(patch)) {
      this.style[name] = value
    }
  }

  /** ancestors yields this panel, then each panel above it, up to the root. */
  *ancestors(): Generator<DomPanel> {
    yield this
    for (let each = this.GetParent(); each; each = each.GetParent()) {
      yield each
    }
  }

  /** top returns the page's top panel above this one. */
  top(): DomPanel {
    return [...this.ancestors()].at(-1) ?? this
  }

  /**
   * lift moves this panel to the top of the page, over every other, as a
   * drag's display panel rides, still styled as where it was.
   */
  lift() {
    const top = this.top().element
    keepSheets(this.element, top)
    top.append(this.element)
    takePadding(this.element)
  }
}

/**
 * targetPanel is the panel an event's target belongs to, or the nearest one
 * above it. A text node belongs to its element.
 */
function targetPanel(target: EventTarget | null): DomPanel | null {
  const element =
    target instanceof Element
      ? target
      : target instanceof Node
        ? target.parentElement
        : null
  return DomPanel.at(element)
}
