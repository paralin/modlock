// A small document for preview tests. The page's panels need elements,
// bubbling events and a font loader, and the stand-in reads sizes from the
// styles a test sets rather than from a layout engine.

type Listener = {
  fn: (event: Event) => void
  once: boolean
}

const listeners = new WeakMap<EventTarget, Map<string, Listener[]>>()

function bucket(target: EventTarget): Map<string, Listener[]> {
  let map = listeners.get(target)
  if (!map) {
    map = new Map()
    listeners.set(target, map)
  }
  return map
}

function listen(
  target: EventTarget,
  type: string,
  fn: (event: Event) => void,
  options?: boolean | AddEventListenerOptions,
): void {
  const once = typeof options === 'object' && (options?.once ?? false)
  const list = bucket(target).get(type) ?? []
  list.push({ fn, once })
  bucket(target).set(type, list)
}

function unlisten(
  target: EventTarget,
  type: string,
  fn: (event: Event) => void,
): void {
  const list = bucket(target).get(type)
  if (!list) return
  const index = list.findIndex((each) => each.fn === fn)
  if (index >= 0) list.splice(index, 1)
}

function testEvent(event: Event): TestEvent {
  return event as unknown as TestEvent
}

function fire(target: EventTarget, event: Event): void {
  const list = bucket(target).get(event.type)
  if (!list) return
  for (const each of list.slice()) {
    if (testEvent(event).stopped) return
    each.fn.call(target, event)
    if (each.once) unlisten(target, event.type, each.fn)
  }
}

class TestEvent {
  readonly type: string
  readonly bubbles: boolean
  readonly cancelable: boolean
  defaultPrevented = false
  stopped = false
  target: EventTarget | null = null

  constructor(type: string, init?: EventInit) {
    this.type = type
    this.bubbles = init?.bubbles ?? false
    this.cancelable = init?.cancelable ?? false
  }

  preventDefault(): void {
    if (this.cancelable) this.defaultPrevented = true
  }

  stopPropagation(): void {
    this.stopped = true
  }
}

class TestMouseEvent extends TestEvent {}

class TestKeyboardEvent extends TestEvent {
  readonly key: string

  constructor(type: string, init?: KeyboardEventInit) {
    super(type, init)
    this.key = init?.key ?? ''
  }
}

class ClassList {
  private readonly names = new Set<string>()

  add(...names: string[]): void {
    for (const name of names) if (name) this.names.add(name)
  }

  remove(...names: string[]): void {
    for (const name of names) this.names.delete(name)
  }

  contains(name: string): boolean {
    return this.names.has(name)
  }

  toggle(name: string, force?: boolean): boolean {
    const on = force ?? !this.names.has(name)
    if (on) this.names.add(name)
    else this.names.delete(name)
    return on
  }
}

class Style {
  private readonly values = new Map<string, string>()

  get position(): string {
    return this.read('position')
  }
  set position(value: string) {
    this.values.set('position', value)
  }
  get left(): string {
    return this.read('left')
  }
  set left(value: string) {
    this.values.set('left', value)
  }
  get top(): string {
    return this.read('top')
  }
  set top(value: string) {
    this.values.set('top', value)
  }
  get width(): string {
    return this.read('width')
  }
  set width(value: string) {
    this.values.set('width', value)
  }
  get height(): string {
    return this.read('height')
  }
  set height(value: string) {
    this.values.set('height', value)
  }
  get overflowX(): string {
    return this.read('overflowX')
  }
  set overflowX(value: string) {
    this.values.set('overflowX', value)
  }
  get overflowY(): string {
    return this.read('overflowY')
  }
  set overflowY(value: string) {
    this.values.set('overflowY', value)
  }
  get display(): string {
    return this.read('display')
  }
  set display(value: string) {
    this.values.set('display', value)
  }
  get pointerEvents(): string {
    return this.read('pointerEvents')
  }
  set pointerEvents(value: string) {
    this.values.set('pointerEvents', value)
  }
  get zIndex(): string {
    return this.read('zIndex')
  }
  set zIndex(value: string) {
    this.values.set('zIndex', value)
  }
  get cssText(): string {
    return ''
  }
  set cssText(value: string) {
    if (!value) this.values.clear()
  }

  setProperty(name: string, value: string): void {
    this.values.set(name, value)
  }

  removeProperty(name: string): string {
    const previous = this.read(name)
    this.values.delete(name)
    return previous
  }

  getPropertyValue(name: string): string {
    return this.read(name)
  }

  private read(name: string): string {
    return this.values.get(name) ?? ''
  }
}

function pixels(value: string | undefined): number {
  const parsed = Number.parseFloat(value ?? '')
  return Number.isFinite(parsed) ? parsed : 0
}

class TestElement {
  readonly tagName: string
  parentElement: TestElement | null = null
  readonly classList = new ClassList()
  readonly style = new Style()
  readonly dataset: Record<string, string> = {}
  textContent = ''
  tabIndex = 0
  id = ''
  private readonly nodes: TestElement[] = []
  private root: TestElement | null = null

  constructor(tag: string) {
    this.tagName = tag.toUpperCase()
  }

  get children(): TestElement[] {
    return this.nodes
  }

  get isConnected(): boolean {
    return this.reaches(this)
  }

  private reaches(node: TestElement | null): boolean {
    while (node) {
      if (node.root === node) return true
      node = node.parentElement
    }
    return false
  }

  append(...nodes: TestElement[]): void {
    for (const node of nodes) {
      node.parentElement?.removeChild(node)
      node.parentElement = this
      this.nodes.push(node)
    }
  }

  remove(): void {
    this.parentElement?.removeChild(this)
    this.parentElement = null
  }

  removeChild(node: TestElement): void {
    const index = this.nodes.indexOf(node)
    if (index >= 0) this.nodes.splice(index, 1)
  }

  addEventListener(
    type: string,
    fn: (event: Event) => void,
    options?: boolean | AddEventListenerOptions,
  ): void {
    listen(this, type, fn, options)
  }

  removeEventListener(type: string, fn: (event: Event) => void): void {
    unlisten(this, type, fn)
  }

  dispatchEvent(event: Event): boolean {
    const path: TestElement[] = [this]
    let parent = this.parentElement
    while (parent) {
      path.push(parent)
      parent = parent.parentElement
    }
    const current = testEvent(event)
    current.target = this
    for (const node of path) {
      if (current.stopped) break
      if (node !== this && !current.bubbles) break
      fire(node, event)
    }
    return !current.defaultPrevented
  }

  querySelector(selector: string): TestElement | null {
    return (
      walk(this).find(
        (element) => element !== this && matches(element, selector),
      ) ?? null
    )
  }

  getBoundingClientRect(): DOMRect {
    const left = pixels(this.style.left)
    const top = pixels(this.style.top)
    const width = pixels(this.style.width)
    const height = pixels(this.style.height)
    return {
      x: left,
      y: top,
      left,
      top,
      width,
      height,
      right: left + width,
      bottom: top + height,
      toJSON() {
        return {}
      },
    }
  }

  setAttribute(): void {}

  removeAttribute(): void {}

  focus(): void {
    rememberFocus(this)
  }

  markRoot(): void {
    this.root = this
  }
}

// className replaces every class, which a number entry's field does.
const classNames = new WeakMap<TestElement, string[]>()

Object.defineProperty(TestElement.prototype, 'className', {
  set(this: TestElement, value: string) {
    for (const name of classNames.get(this) ?? []) this.classList.remove(name)
    const next = value.split(/\s+/).filter(Boolean)
    classNames.set(this, next)
    for (const name of next) this.classList.add(name)
  },
  get(this: TestElement) {
    return (classNames.get(this) ?? []).join(' ')
  },
})

class TestInput extends TestElement {
  value = ''
  type = ''
  inputMode = ''

  constructor() {
    super('input')
  }
}

class TestButton extends TestElement {
  type = ''

  constructor() {
    super('button')
  }
}

class TestTextArea extends TestElement {
  constructor() {
    super('textarea')
  }
}

function walk(element: TestElement): TestElement[] {
  const found = [element]
  for (const child of element.children) found.push(...walk(child))
  return found
}

function matches(element: TestElement, selector: string): boolean {
  const id = /^\[data-id="(.*)"\]$/.exec(selector)
  if (id) return element.dataset.id === id[1]
  const tagged = /^([a-z]*)(?:\.([\w-]+))?$/.exec(selector)
  if (!tagged || selector === '') return false
  const [, tag, name] = tagged
  if (!tag && !name) return false
  if (tag && element.tagName.toLowerCase() !== tag) return false
  if (name && !element.classList.contains(name)) return false
  return true
}

let focused: TestElement | null = null

function rememberFocus(element: TestElement): void {
  focused = element
}

class TestDocument {
  readonly documentElement: TestElement
  readonly body: TestElement
  get activeElement(): TestElement | null {
    return focused
  }
  readonly fonts = {
    ready: Promise.resolve(),
    load: (): Promise<unknown[]> => Promise.resolve([]),
  }

  constructor() {
    this.documentElement = new TestElement('html')
    this.documentElement.markRoot()
    this.body = new TestElement('body')
    this.documentElement.append(this.body)
  }

  createElement(tag: string): TestElement {
    switch (tag) {
      case 'input':
        return new TestInput()
      case 'button':
        return new TestButton()
      case 'textarea':
        return new TestTextArea()
      default:
        return new TestElement(tag)
    }
  }

  getElementById(id: string): TestElement | null {
    return (
      walk(this.documentElement).find((element) => element.id === id) ?? null
    )
  }

  querySelector(selector: string): TestElement | null {
    return (
      walk(this.documentElement).find((element) =>
        matches(element, selector),
      ) ?? null
    )
  }

  addEventListener(
    type: string,
    fn: (event: Event) => void,
    options?: boolean | AddEventListenerOptions,
  ): void {
    listen(this, type, fn, options)
  }

  removeEventListener(type: string, fn: (event: Event) => void): void {
    unlisten(this, type, fn)
  }

  dispatchEvent(event: Event): boolean {
    const current = testEvent(event)
    current.target = this
    fire(this, event)
    return !current.defaultPrevented
  }
}

class Observer {
  observe(): void {}
  unobserve(): void {}
  disconnect(): void {}
}

let installed = false

/** installTestDocument stands a document in for the page, once. */
export function installTestDocument(): void {
  if (installed) return
  installed = true
  const document = new TestDocument()
  const globals = globalThis as unknown as Record<string, unknown>
  globals.document = document
  globals.Node = TestElement
  globals.Element = TestElement
  globals.HTMLElement = TestElement
  globals.HTMLInputElement = TestInput
  globals.HTMLTextAreaElement = TestTextArea
  globals.HTMLButtonElement = TestButton
  globals.Event = TestEvent
  globals.MouseEvent = TestMouseEvent
  globals.KeyboardEvent = TestKeyboardEvent
  globals.MutationObserver = Observer
  globals.ResizeObserver = Observer
  globals.CSS = { escape: (value: string) => value }
  globals.getComputedStyle = () =>
    ({
      fontFamily: '',
      paddingTop: '0',
      paddingBottom: '0',
    }) as CSSStyleDeclaration
  globals.innerWidth = 1920
  globals.innerHeight = 1080
}
