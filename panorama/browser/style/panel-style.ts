import { applyStyle } from './apply.js'
import { camel, kebab } from './names.js'

/** styles holds the styles of each panel, by its element. */
const styles = new WeakMap<Element, PanelStyle>()

/**
 * PanelStyle is the styles of one panel: the values code and its layout wrote,
 * and those the style sheets give it where nothing was written.
 */
export class PanelStyle {
  /** of returns the styles of the panel an element belongs to, if any. */
  static of(element: Element): PanelStyle | undefined {
    return styles.get(element)
  }

  /**
   * written holds the styles code and the layout set, by the name each was
   * written with. Setting one wins over the style sheets; clearing one, by
   * null or a delete, gives the sheets' value back.
   */
  readonly written: Record<string, string>
  /** sheeted holds the values the style sheets gave the panel, by name. */
  private readonly sheeted = new Map<string, string>()

  constructor(private readonly element: HTMLElement) {
    // Engine style writes arrive one property at a time.
    styles.set(element, this)
    const clear = (target: Record<string, string>, name: string) => {
      delete target[name]
      applyStyle(element, name, this.sheeted.get(kebab(name)) ?? '')
      return true
    }
    this.written = new Proxy<Record<string, string>>(
      {},
      {
        set(target, name: string, value: string | null) {
          if (value === null) return clear(target, name)
          target[name] = value
          applyStyle(element, name, value)
          return true
        },
        deleteProperty: clear,
      },
    )
  }

  /** sheets returns a copy of the values the style sheets give the panel. */
  sheets(): Map<string, string> {
    return new Map(this.sheeted)
  }

  /** applySheets writes the values the style sheets now give the panel. */
  applySheets(values: ReadonlyMap<string, string>): void {
    for (const [name, value] of values) {
      if (this.sheeted.get(name) === value) continue
      this.sheeted.set(name, value)
      if (!(camel(name) in this.written)) applyStyle(this.element, name, value)
    }
    for (const name of this.sheeted.keys()) {
      if (values.has(name)) continue
      this.sheeted.delete(name)
      if (!(camel(name) in this.written)) applyStyle(this.element, name, '')
    }
  }
}
