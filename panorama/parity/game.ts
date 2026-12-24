// Game is a stand-in for the part of Panorama the renderer reaches: a tree of
// panels, a clock, events and the pointer. It logs what the renderer sends and
// counts what it writes, so two renderers can be compared call for call.

/** Handler answers a panel event. */
type Handler = (...values: unknown[]) => unknown

/** FakePanel records what the renderer does to one panel. */
export class FakePanel {
  children: FakePanel[] = []
  parent: FakePanel | null = null
  readonly events = new Map<string, Handler>()
  readonly native = new Map<string, Handler>()
  readonly attributes = new Map<string, string>()
  readonly dialog: Record<string, string> = {}
  readonly options: FakePanel[] = []
  readonly classes: string[] = []
  private readonly fields = {
    hittest: true,
    enabled: true,
    text: '',
    value: 0,
    checked: false,
  }
  private readonly styles: Record<string, string | null> = {}
  image = ''
  layout = ''
  selected = ''
  valid = true
  accepts = false
  /** sheets is what the panel's style sheets show; null names nothing. */
  sheets: boolean | null = true
  private drawn = true
  readonly made: number

  /** style repaints the panel on each write of visibility. */
  readonly style = new Proxy(this.styles, {
    set: (target, name: string, value: string | null) => {
      this.game.writes++
      target[name] = value
      if (name === 'visibility') this.paint()
      return true
    },
  })

  constructor(
    private readonly game: Game,
    readonly paneltype: string,
    readonly id: string,
    readonly properties: Readonly<Record<string, string>> = {},
  ) {
    this.made = game.laid
  }

  /** paint shows the inline visibility, else the sheets', else the last. */
  paint(): void {
    const inline = this.styles.visibility
    this.drawn =
      inline != null ? inline === 'visible' : (this.sheets ?? this.drawn)
  }

  get visible(): boolean {
    return this.drawn
  }
  set visible(value: boolean) {
    this.style.visibility = value ? 'visible' : 'collapse'
  }
  get hittest(): boolean {
    return this.fields.hittest
  }
  set hittest(value: boolean) {
    this.set('hittest', value)
  }
  get enabled(): boolean {
    return this.fields.enabled
  }
  set enabled(value: boolean) {
    this.set('enabled', value)
  }
  get text(): string {
    return this.fields.text
  }
  set text(value: string) {
    this.set('text', value)
  }
  get value(): number {
    return this.fields.value
  }
  set value(value: number) {
    this.set('value', value)
  }
  get checked(): boolean {
    return this.fields.checked
  }
  set checked(value: boolean) {
    this.set('checked', value)
  }
  private set<K extends keyof FakePanel['fields']>(
    name: K,
    value: FakePanel['fields'][K],
  ): void {
    this.game.writes++
    this.fields[name] = value
  }

  // The game lays a panel out some time after a script makes it.
  get actuallayoutwidth(): number {
    return this.made < this.game.laid ? 400 : 0
  }
  get actuallayoutheight(): number {
    return this.made < this.game.laid ? 160 : 0
  }
  readonly actualuiscale_x = 2
  readonly actualuiscale_y = 2
  GetPositionWithinWindow(): { x: number; y: number } {
    const at = this.parent?.children.indexOf(this) ?? 0
    return { x: 100, y: 20 * at }
  }

  IsValid(): boolean {
    return this.valid
  }
  GetParent(): FakePanel | null {
    return this.parent
  }
  GetChildCount(): number {
    return this.children.length
  }
  GetChild(index: number): FakePanel | null {
    return this.children[index] ?? null
  }
  FindChild(id: string): FakePanel | null {
    return this.children.find((child) => child.id === id) ?? null
  }
  FindChildTraverse(id: string): FakePanel | null {
    return this.inside().find((panel) => panel.id === id) ?? null
  }
  FindChildrenWithClassTraverse(name: string): FakePanel[] {
    return this.inside().filter((panel) => panel.BHasClass(name))
  }

  /** inside returns every panel in this one, each before what it holds. */
  inside(): FakePanel[] {
    return this.children.flatMap((child) => [child, ...child.inside()])
  }

  BHasClass(name: string): boolean {
    return this.classes.includes(name)
  }
  AddClass(name: string): void {
    this.game.writes++
    if (!this.BHasClass(name)) this.classes.push(name)
  }
  RemoveClass(name: string): void {
    this.game.writes++
    if (this.BHasClass(name)) this.classes.splice(this.classes.indexOf(name), 1)
  }

  BHasKeyFocus(): boolean {
    return this.game.focus === this
  }
  BHasDescendantKeyFocus(): boolean {
    return this.inside().some((panel) => panel.BHasKeyFocus())
  }
  SetFocus(): void {
    this.game.log.push(`focus ${this.name}`)
    this.game.focus = this
  }
  SetAcceptsFocus(accepts: boolean): void {
    this.accepts = accepts
  }

  MoveChildBefore(child: FakePanel, before: FakePanel): void {
    this.game.writes++
    this.children.splice(this.children.indexOf(child), 1)
    this.children.splice(this.children.indexOf(before), 0, child)
  }
  MoveChildAfter(child: FakePanel, after: FakePanel): void {
    this.game.writes++
    this.children.splice(this.children.indexOf(child), 1)
    this.children.splice(this.children.indexOf(after) + 1, 0, child)
  }
  DeleteAsync(seconds: number): void {
    this.game.writes++
    // What the panel holds goes with it once the frame ends.
    const remove = () => {
      const at = this.parent?.children.indexOf(this) ?? -1
      if (at >= 0) this.parent?.children.splice(at, 1)
      this.valid = false
      this.game.schedule(0, () => {
        for (const panel of this.inside()) panel.valid = false
      })
    }
    if (seconds > 0) this.game.schedule(seconds, remove)
    else remove()
  }

  SetPanelEvent(event: string, handler: Handler): void {
    this.game.writes++
    this.events.set(event, handler)
  }
  ClearPanelEvent(event: string): void {
    this.events.delete(event)
  }
  SetImage(path: string): void {
    this.game.writes++
    this.image = path
  }
  SetAttributeString(name: string, value: string): void {
    this.game.writes++
    this.attributes.set(name, value)
  }
  GetAttributeString(name: string, fallback: string): string {
    return this.attributes.get(name) ?? fallback
  }
  SetDialogVariable(name: string, value: string): void {
    this.game.writes++
    this.dialog[name] = value
  }
  AddOption(option: FakePanel): void {
    this.game.writes++
    this.options.push(option)
  }
  SetSelected(id: string): void {
    this.game.writes++
    this.selected = id
  }
  GetSelected(): FakePanel | null {
    return this.options.find((option) => option.id === this.selected) ?? null
  }

  /** BLoadLayout builds the layout's named panels, unless its file is missing. */
  BLoadLayout(path: string): boolean {
    // A sheet loads no panels; a layout brings the two its bindings name.
    this.game.writes++
    if (path.includes('missing')) return false
    this.layout = path
    if (!path.includes('.css')) {
      for (const id of ['title', 'go']) this.game.make('Label', this, id)
    }
    return true
  }

  /** name says which panel this is in the log. */
  get name(): string {
    return `${this.paneltype}#${this.id}`
  }

  /** show writes the panel and all it holds, one line for each. */
  show(depth = 0): string {
    // Sort what has no order, so only a real difference shows.
    const { fields, styles, properties, classes, attributes, dialog } = this
    const styled = Object.entries(styles)
      .filter(([, value]) => value !== null)
      .sort(([a], [b]) => (a < b ? -1 : 1))
    const line = JSON.stringify([
      this.name,
      Object.entries(properties).sort(([a], [b]) => (a < b ? -1 : 1)),
      fields,
      styled,
      [...classes].sort(),
      [...attributes].sort(([a], [b]) => (a < b ? -1 : 1)),
      dialog,
      [this.image, this.layout, this.selected, this.drawn, this.accepts],
      [...this.events.keys(), ...this.native.keys()].sort(),
    ])
    const rest = this.children.map((child) => child.show(depth + 1))
    return [' '.repeat(depth) + line, ...rest].join('\n')
  }
}

/** Game is one player's game while a renderer draws in it. */
export class Game {
  /** log holds what the renderer sent, played and dispatched. */
  readonly log: string[] = []
  /** writes counts the calls that change a panel. */
  writes = 0
  /** time is the clock in seconds. */
  time = 1000
  /** laid counts the times the game laid its panels out. */
  laid = 0
  /** focus is the panel that has the keyboard. */
  focus: FakePanel | null = null
  /** pointer is where the pointer is across the window, in pixels. */
  pointer = 200
  /** all holds every panel made, the deleted ones included. */
  readonly all: FakePanel[] = []
  readonly root = new FakePanel(this, 'CitadelHud', 'Hud')
  private queue: { at: number; order: number; run: () => void }[] = []
  private order = 0

  /** make adds a panel to parent, as $.CreatePanel does. */
  make(
    type: string,
    parent: FakePanel,
    id: string,
    properties?: Record<string, string>,
  ): FakePanel {
    // Attach the panel; a text entry comes with its placeholder.
    this.writes++
    const panel = new FakePanel(this, type, id, properties)
    panel.parent = parent
    parent.children.push(panel)
    this.all.push(panel)
    if (type === 'TextEntry') this.make('Label', panel, 'PlaceholderText')
    return panel
  }

  /** schedule runs run after seconds of this game's clock. */
  schedule(seconds: number, run: () => void): void {
    this.queue.push({ at: this.time + seconds, order: this.order++, run })
  }

  /** advance moves the clock on, running what comes due, then lays out. */
  advance(seconds: number): void {
    // Two callbacks for one moment run in the order they were scheduled. The
    // game runs a callback for no delay on its next frame.
    const until = this.time + seconds
    const soon = (at: number) => at <= until + 1e-9
    for (let ran = 0; ran < 2000; ran++) {
      const due = this.queue
        .filter(({ at }) => soon(at))
        .sort((a, b) => a.at - b.at || a.order - b.order)[0]
      if (!due) break
      this.queue.splice(this.queue.indexOf(due), 1)
      this.time = Math.max(this.time, due.at)
      due.run()
    }
    this.time = until
    this.laid++
  }

  /** fire runs a panel's handler for event, and logs what it returns. */
  fire(panel: FakePanel, event: string, ...values: unknown[]): void {
    // The game acts on what a native handler returns, so log that too.
    const native = panel.native.get(event)
    const handler = native ?? panel.events.get(event)
    this.log.push(`on ${panel.name} ${event}`)
    const answer = handler?.(...values)
    if (native) this.log.push(`answered ${String(answer)}`)
  }

  /** panorama is the script API the renderer is given. */
  readonly panorama = {
    CreatePanel: (
      type: string,
      parent: FakePanel,
      id: string,
      properties?: Record<string, string>,
    ) => this.make(type, parent, id, properties),
    DispatchEvent: (event: string, ...values: unknown[]) => {
      if (event === 'DropInputFocus') this.focus = null
      this.log.push(
        [event, ...values]
          .map((value) =>
            value instanceof FakePanel ? value.name : String(value),
          )
          .join(' '),
      )
    },
    // One draw or two in a step may each say the same thing.
    Msg: (...values: unknown[]) => {
      const line = `msg ${values.map(String).join(' ')}`
      if (!this.log.includes(line)) this.log.push(line)
    },
    MousePosition: () => ({ x: this.pointer, y: 0 }),
    RegisterEventHandler: (
      event: string,
      panel: FakePanel,
      handler: Handler,
    ) => {
      panel.native.set(event, handler)
    },
    PlaySound: (sound: string) => {
      this.log.push(`sound ${sound}`)
      return this.log.length
    },
    StopSound: () => {
      this.log.push('sound stopped')
    },
    Schedule: (seconds: number, run: () => void) => {
      this.schedule(seconds, run)
    },
    Localize: (token: string, panel: FakePanel) =>
      `${token} ${JSON.stringify(panel.dialog)}`,
    Language: () => 'english',
  }

  /** take returns what happened since the last take, and the panels now. */
  take(): string {
    return [...this.log.splice(0), this.root.show()].join('\n')
  }
}

/** within runs run on game's clock, with chance taken out of it. */
export function within<T>(game: Game, run: () => T): T {
  // Put the real clock and chance back even if run throws.
  const { now } = Date
  const { random } = Math
  let called = 0
  Date.now = () => Math.round(game.time * 1000)
  Math.random = () => ++called / 1024
  try {
    return run()
  } finally {
    Date.now = now
    Math.random = random
  }
}
