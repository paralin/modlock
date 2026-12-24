// A layout's bindings set the text, visibility, classes, style and image of
// panels the layout's author named, and take their presses, while the layout
// keeps its own fonts, art and localization.
//
// LayoutBinding.tla gives the states. Once the layout loads, every binding
// applies; each later draw applies what it brings. A layout's script may build
// its panels anew when it reads new data, so once it has, a deleted bound panel
// makes the drawing look up every panel again. A binding writes a property only
// while it sets one, and puts the author's value back after. An image cannot be
// read back, so it stays until the layout loads again.

import type { Binding } from '../../src/wasm/ui/ui.pb.js'
import { attempt, type Panel, type Panorama } from './panel.js'
import { styleOf } from './props.js'

/** BindingPort is what a layout's bindings reach the drawing through. */
export interface BindingPort {
  /** localize returns token's text for panel, or null when it has none. */
  localize(
    panel: Panel,
    token: string,
    variables: Record<string, string>,
  ): string | null
  /** image returns path as the panel loads it, or '' for none. */
  image(path: string): string
  /** press sends the press of the bound panel named panel. */
  press(panel: string): void
}

/** Value is a panel property's value; a null style clears the inline one. */
type Value = string | boolean | null

/** Bound is one named panel of a layout as the drawing last bound it. */
interface Bound {
  /** panel is the found panel, or null while the layout has none by name. */
  panel: Panel | null
  binding: Binding
  /**
   * kept holds the author's value of each property a binding sets: text,
   * visible, or a style property as style.<name>.
   */
  readonly kept: Map<string, Value>
  /** classes holds each class a binding added that the panel lacked. */
  readonly classes: Set<string>
  /** image is the path a binding last set, or null. */
  image: string | null
}

/** LayoutBindings binds the named panels of one loaded layout. */
export class LayoutBindings {
  private readonly bound = new Map<string, Bound>()
  /** listened holds each panel whose presses the drawing hears. */
  private readonly listened = new WeakSet<Panel>()
  /** missing holds each name already logged as not in the layout. */
  private readonly missing = new Set<string>()
  /** loading is true until a layout that loads later has its panels. */
  private loading: boolean

  /** label names the layout in a log line, such as "arena shop.xml". */
  constructor(
    private readonly panorama: Panorama,
    private readonly layout: Panel,
    private readonly label: string,
    private readonly port: BindingPort,
  ) {
    this.loading = layout.WhenLoaded !== undefined
    layout.WhenLoaded?.(() => {
      this.loading = false
      this.settle()
    })
  }

  /** draw takes the mod's bindings and applies each to the panel it found. */
  draw(bindings: readonly Binding[]): void {
    // Put back what a dropped binding set.
    const names = new Set(bindings.map((binding) => binding.panel ?? ''))
    for (const [name, bound] of this.bound) {
      if (names.has(name)) continue
      this.apply(name, bound, {})
      this.bound.delete(name)
    }

    // Keep and apply each binding that stays or arrives.
    for (const binding of bindings) {
      const name = binding.panel ?? ''
      const bound = this.bound.get(name) ?? unbound(null)
      bound.binding = binding
      this.bound.set(name, bound)
      this.apply(name, bound, binding)
    }
  }

  /**
   * settle runs once the layout's script has read the draw's data. It finds
   * each panel it has not found, and when a found one was deleted it finds
   * and binds them all again, since the script built its panels anew.
   */
  settle(): void {
    // Wait for a layout that is still loading, which settles once it has.
    if (this.loading) return

    // Find what is new or was deleted, then apply each binding.
    const rebuilt = [...this.bound.values()].some(
      ({ panel }) => panel !== null && !panel.IsValid(),
    )
    for (const [name, { panel, binding }] of this.bound) {
      if (rebuilt || panel === null) {
        // A newly found panel has the author's values, none of them kept.
        const found = this.layout.FindChildTraverse(name)
        this.bound.set(name, { ...unbound(found), binding })
        if (!found && !this.missing.has(name)) {
          this.missing.add(name)
          this.panorama.Msg(`[Modlock] ${this.label} has no panel ${name}`)
        }
      }
      this.apply(name, this.bound.get(name)!, binding)
    }
  }

  /**
   * apply writes what binding sets on the entry's panel, and puts back the
   * author's value of each property it no longer sets.
   */
  private apply(name: string, bound: Bound, binding: Binding): void {
    // A layout's own script may have deleted the panel.
    const { panel, kept, classes } = bound
    if (!panel?.IsValid()) return

    // Put back each value the binding dropped, then keep and write each it
    // sets.
    const wanted = this.values(panel, binding)
    for (const [key, value] of kept) {
      if (wanted.has(key)) continue
      kept.delete(key)
      this.write(panel, key, value)
    }
    for (const [key, value] of wanted) {
      const now = read(panel, key)
      if (!kept.has(key)) kept.set(key, now)
      if (now !== value) this.write(panel, key, value)
    }

    // Take off only the classes a binding added, so the author's own stay.
    const names = new Set(binding.classes)
    for (const each of classes) {
      if (names.has(each)) continue
      classes.delete(each)
      this.attempt('remove a class', () => panel.RemoveClass(each))
    }
    for (const each of names) {
      if (classes.has(each) || panel.BHasClass?.(each)) continue
      classes.add(each)
      this.attempt('add a class', () => panel.AddClass(each))
    }

    // Load the image when its path changes.
    const image = this.port.image(binding.image ?? '')
    if (image && image !== bound.image) {
      bound.image = image
      this.attempt('set an image', () => panel.SetImage(image))
    }

    // Hear the panel's presses once, beside any handler its author gave it.
    // Each reaches the mod only while the current draw binds it to press.
    if (!binding.press || this.listened.has(panel)) return
    this.listened.add(panel)
    this.panorama.RegisterEventHandler?.('Activated', panel, () => {
      const now = this.bound.get(name)
      if (now?.panel === panel && now.binding.press && panel.IsValid()) {
        this.port.press(name)
      }
    })
  }

  /** values returns each property binding sets on panel, by its key. */
  private values(panel: Panel, binding: Binding): Map<string, Value> {
    // A token shows in the player's language, or as the binding's own text.
    const values = new Map<string, Value>()
    const { token, text, visible, style, variables = {} } = binding
    const localized = token
      ? (this.port.localize(panel, token, variables) ?? (text || token))
      : text
    if (localized !== undefined) values.set('text', localized)
    if (visible !== undefined) values.set('visible', visible)

    // A style means the same here as on one of the mod's own nodes.
    if (!style) return values
    for (const [name, value] of Object.entries(styleOf(style))) {
      values.set(`style.${name}`, value)
    }
    return values
  }

  private write(panel: Panel, key: string, value: Value): void {
    const name = key.replace('style.', '')
    this.attempt(`set ${key.replace('.', ' ')}`, () => {
      if (key === 'text') panel.text = String(value)
      else if (key === 'visible') panel.visible = value === true
      else panel.style[name] = value === null ? null : String(value)
    })
  }

  private attempt(what: string, fn: () => void): void {
    attempt(this.panorama, what, fn)
  }
}

/** unbound returns an entry for panel that nothing is set on yet. */
function unbound(panel: Panel | null): Bound {
  return {
    panel,
    binding: {},
    kept: new Map(),
    classes: new Set(),
    image: null,
  }
}

/** read returns the value of panel's property named key. */
function read(panel: Panel, key: string): Value {
  if (key === 'text') return panel.text
  if (key === 'visible') return panel.visible
  return panel.style[key.replace('style.', '')] ?? null
}
