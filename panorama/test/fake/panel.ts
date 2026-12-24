// FakePanel stands in for a Panorama panel in the renderer's tests.

/** FakePanel records what the renderer does to one panel. */
export class FakePanel {
  children: FakePanel[] = []
  parent: FakePanel | null = null
  hittest = true
  enabled = true
  text = ''
  value = 0
  actuallayoutwidth = 200
  actualuiscale_x = 2
  actuallayoutheight = 0
  GetPositionWithinWindow() {
    return { x: 100, y: 0 }
  }
  checked = false
  /**
   * sheet is what the panel's style sheets draw under its classes: the
   * game's own switch, which never writes the inline value. Null is sheets
   * that name no visibility for the panel, where it keeps what it last drew.
   */
  get sheet(): boolean | null {
    return this.sheets
  }
  set sheet(shown: boolean | null) {
    this.sheets = shown
    this.paint()
  }
  private sheets: boolean | null = true
  /** drawn is what the panel draws, which Panorama keeps when nothing names it. */
  private drawn = true
  private paint() {
    const inline = this.style.visibility
    this.drawn =
      inline != null ? inline === 'visible' : (this.sheets ?? this.drawn)
  }
  image = ''
  url = ''
  layout = ''
  valid = true
  /** style repaints the panel on each visibility write, as Panorama does. */
  style = new Proxy<Record<string, string | null>>(
    {},
    {
      set: (target, name: string, value: string | null) => {
        target[name] = value
        if (name === 'visibility') this.paint()
        return true
      },
    },
  )
  events = new Map<string, () => void>()
  attributes = new Map<string, string>()
  classes: string[] = []
  classChanges: string[] = []
  dialog: Record<string, string> = {}
  options: FakePanel[] = []
  selected = ''
  deleteSeconds = -1
  focused = false

  BHasKeyFocus() {
    return this.focused
  }
  BHasDescendantKeyFocus(): boolean {
    return this.children.some(
      (child) => child.BHasKeyFocus() || child.BHasDescendantKeyFocus(),
    )
  }
  SetFocus() {
    this.focused = true
  }

  constructor(
    readonly paneltype: string,
    readonly id: string,
    readonly properties?: Record<string, string>,
  ) {}

  /**
   * visible is Panorama's: it reads the drawn visibility, the inline value
   * over the sheets, and writes the inline value, which then outlives every
   * class change.
   */
  get visible() {
    return this.drawn
  }
  set visible(shown: boolean) {
    this.style.visibility = shown ? 'visible' : 'collapse'
  }

  IsValid() {
    return this.valid
  }
  GetParent() {
    return this.parent
  }
  GetChildCount() {
    return this.children.length
  }
  GetChild(index: number) {
    return this.children[index] ?? null
  }
  MoveChildBefore(child: FakePanel, before: FakePanel) {
    this.children.splice(this.children.indexOf(child), 1)
    this.children.splice(this.children.indexOf(before), 0, child)
  }
  MoveChildAfter(child: FakePanel, after: FakePanel) {
    this.children.splice(this.children.indexOf(child), 1)
    this.children.splice(this.children.indexOf(after) + 1, 0, child)
  }
  SetImage(path: string) {
    this.image = path
  }
  SetURL(url: string) {
    this.url = url
  }
  SetPanelEvent(event: string, handler: () => void) {
    this.events.set(event, handler)
  }
  ClearPanelEvent(event: string) {
    this.events.delete(event)
  }
  SetAttributeString(name: string, value: string) {
    this.attributes.set(name, value)
  }

  GetAttributeString(name: string, fallback: string) {
    return this.attributes.get(name) ?? fallback
  }
  /** built builds the panels a loaded layout's file holds, if a test sets it. */
  static built: ((panel: FakePanel) => void) | null = null
  BLoadLayout(path: string) {
    FakePanel.built?.(this)
    this.layout = path
    return !path.includes('missing')
  }
  FindChild(id: string): FakePanel | null {
    return this.children.find((panel) => panel.id === id) ?? null
  }
  FindChildTraverse(id: string): FakePanel | null {
    return this.descendants().find((panel) => panel.id === id) ?? null
  }
  FindChildrenWithClassTraverse(name: string) {
    return this.descendants().filter((panel) => panel.classes.includes(name))
  }
  BHasClass(name: string) {
    return this.classes.includes(name)
  }
  AddClass(name: string) {
    this.classes.push(name)
    this.classChanges.push(`+${name}`)
  }
  RemoveClass(name: string) {
    this.classes.splice(this.classes.indexOf(name), 1)
    this.classChanges.push(`-${name}`)
  }
  descendants(): FakePanel[] {
    return this.children.flatMap((child) => [child, ...child.descendants()])
  }
  DeleteAsync(seconds: number) {
    this.valid = false
    this.deleteSeconds = seconds
    this.parent?.children.splice(this.parent.children.indexOf(this), 1)
  }
  SetDialogVariable(name: string, value: string) {
    this.dialog[name] = value
  }
  AddOption(option: FakePanel) {
    this.options.push(option)
  }
  SetSelected(id: string) {
    this.selected = id
  }
  GetSelected() {
    return this.options.find((option) => option.id === this.selected) ?? null
  }
}
