import { fit } from '../style/font.js'
import { format } from './formats.js'
import { gameText } from './game-text.js'
import { type AddPicture, markupNodes } from './markup.js'
import { fillPlaces, localize, type Value } from './places.js'

/** texts holds the text of each panel, by its element. */
const texts = new WeakMap<Element, LabelText>()

/**
 * changed holds the panels whose dialog variables changed in the current task,
 * whose labels fill again once the task is done.
 */
const changed = new Set<LabelText>()

/**
 * LabelText is one panel's text and dialog variables. A label's text fills its
 * places from its own panel's variables and those of the panels above it, the
 * nearest first.
 */
export class LabelText {
  /**
   * refill fills again the text of each label with places in the subtree of
   * a panel whose dialog variables changed, once for each label however many
   * of its panels changed.
   */
  private static refill(): void {
    const from = [...changed]
    changed.clear()
    const filled = new Set<LabelText>()
    for (const { element } of from) {
      for (const each of [element, ...element.querySelectorAll('.p')]) {
        const label = texts.get(each)
        if (!label?.places || filled.has(label)) continue
        filled.add(label)
        label.write()
      }
    }
  }

  private readonly variables: Record<string, Value> = {}
  /**
   * source is the text last assigned, before dialog variables fill its places,
   * or null when none has been.
   */
  private source: string | null = null
  /** markup is whether the text is HTML, as a label's html attribute. */
  private markup = false

  /** changed writes the text again once words it waited for have come. */
  private readonly changed = () => this.write()

  /** addPicture makes the panel of each image in the label's markup. */
  constructor(
    private readonly element: HTMLElement,
    private readonly addPicture: AddPicture,
  ) {
    texts.set(element, this)
  }

  /** places is whether the label's text may have places to fill. */
  get places(): boolean {
    return !!this.source && /[{#]/.test(this.source)
  }

  /** text is what the label shows, with its places filled. */
  get text(): string {
    return this.source === null
      ? (this.element.textContent ?? '')
      : this.fill(this.source)
  }
  set text(value: string) {
    this.source = value
    this.write()
  }

  get html(): boolean {
    return this.markup
  }
  set html(value: boolean) {
    this.markup = value
    this.element.classList.toggle('html-text', value)
    this.write()
  }

  /**
   * setVariable keeps a dialog variable's value, then fills the labels in this
   * panel's subtree once the current task has set all of its variables.
   */
  setVariable(name: string, value: Value): void {
    if (this.variables[name] === value) return
    this.variables[name] = value
    if (changed.size === 0) queueMicrotask(() => LabelText.refill())
    changed.add(this)
  }

  /** localize returns what the page shows for a localization token here. */
  localize(token: string): string {
    const lookup = (name: string) => this.variable(name)
    const text = gameText(token)
    return text === undefined
      ? localize(token, this.variables, lookup, format)
      : fillPlaces(text, lookup, format)
  }

  /**
   * variable returns the value of name held by this panel or the nearest one
   * above it.
   */
  private variable(name: string): Value | undefined {
    const value = this.variables[name]
    if (value !== undefined) return value
    const above = this.element.parentElement
    return above ? texts.get(above)?.variable(name) : undefined
  }

  /**
   * fill fills the places of text, or of the game's own text when it is a
   * token, from the dialog variables. One with no value shows nothing.
   */
  private fill(text: string): string {
    const words = gameText(text, this.changed) ?? text
    return fillPlaces(
      words,
      (name) => this.variable(name),
      (kind, value) => format(kind, value, this.changed),
      () => '',
    )
  }

  /**
   * write shows the text with its places filled, as HTML when the label asked
   * for it. A panel that never received text is left alone, so filling a
   * parent's variables cannot drop its children.
   */
  private write(): void {
    // Write the text, then let its new length fit the label.
    if (this.source === null) return
    const filled = this.fill(this.source)
    if (this.markup)
      this.element.replaceChildren(...markupNodes(filled, this.addPicture))
    else this.element.textContent = filled
    this.element.classList.toggle('blank', filled === '')
    fit(this.element)
  }
}
