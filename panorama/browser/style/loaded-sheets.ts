// The style sheets the page's layouts loaded, each styling the subtree of the
// panel its layout loaded into, and the cascade that runs again as the page
// changes.

import { cascade, type Rule, type Scope } from '../sheets.js'
import { PanelStyle } from './panel-style.js'

/**
 * scopes holds every loaded sheet with the element it styles, in load order,
 * so a later sheet wins a tie.
 */
const scopes: Scope[] = []

/**
 * styled holds the panels the last restyle gave sheet values, so a panel the
 * sheets no longer match loses them.
 */
let styled = new Set<PanelStyle>()

/**
 * lifted holds each element moved out of its layout with the values the sheets
 * gave the panels in it there, since a rule that names a panel it was under
 * no longer matches it.
 */
const lifted = new Map<
  Element,
  { readonly parent: Element | null; readonly values: Values }
>()

/** Values are the values sheets give panels, by element and property. */
type Values = ReadonlyMap<Element, ReadonlyMap<string, string>>

/** pending is true while a restyle waits for the current task to finish. */
let pending = false

/** addSheet styles element and its subtree with a sheet's rules. */
export function addSheet(element: Element, rules: readonly Rule[]): void {
  scope(element, rules)
  restyle()
}

/**
 * keepSheets keeps the style sheets of the layout an element is in styling it
 * after it moves to parent, out of that layout's subtree, as a drag's display
 * panel does when it rides at the top: a sheet styles only the subtree of the
 * panel its layout loaded into, so a panel lifted out would lose them. It
 * also keeps the values the panels in it have now, until it leaves parent, for
 * the rules that name a panel it was under.
 */
export function keepSheets(element: Element, parent: Element): void {
  // A copy, since the loop adds to scopes.
  for (const each of scopes.slice()) {
    if (each.element.contains(element)) scope(element, each.rules)
  }
  const values = new Map(
    [element, ...element.querySelectorAll('.p')].flatMap((each) => {
      const given = PanelStyle.of(each)?.sheets()
      return given?.size ? [[each, given] as const] : []
    }),
  )
  lifted.set(element, { parent, values })
}

/** scope records that rules style element, once. */
function scope(element: Element, rules: readonly Rule[]): void {
  if (scopes.some((s) => s.element === element && s.rules === rules)) return
  scopes.push({ element, rules })
}

/**
 * restyle runs the cascade again once the current task's changes are done,
 * however many ask for it, and writes each panel's changed values. It runs
 * before the browser paints, so a new panel first shows with its sheet values,
 * as Panorama's do, rather than transitioning to them from the defaults.
 */
function restyle(): void {
  if (pending) return
  pending = true
  queueMicrotask(() => {
    // Drop the sheets of panels no longer on the page.
    pending = false
    for (let i = scopes.length - 1; i >= 0; i--)
      if (!scopes[i]?.element.isConnected) scopes.splice(i, 1)

    // Write each matched panel's values, then clear those no rule matches.
    const next = new Set<PanelStyle>()
    for (const [element, values] of withLifted(cascade(scopes))) {
      const style = PanelStyle.of(element)
      if (!style) continue
      style.applySheets(values)
      next.add(style)
    }
    for (const style of styled)
      if (!next.has(style)) style.applySheets(new Map())
    styled = next
  })
}

/** withLifted gives lifted panels the values they had where no rule does now. */
function withLifted(matched: Map<Element, Map<string, string>>): Values {
  for (const [element, { parent, values }] of lifted) {
    if (element.parentElement !== parent) {
      lifted.delete(element)
      continue
    }
    for (const [each, had] of values)
      matched.set(each, new Map([...had, ...(matched.get(each) ?? [])]))
  }
  return matched
}

// A new panel, a class change or a change of hover, press or focus can change
// which rules match; with no sheet loaded there is nothing to restyle.
const watch = () => {
  if (scopes.length) restyle()
}
new MutationObserver(watch).observe(document, {
  subtree: true,
  childList: true,
  attributes: true,
  attributeFilter: ['class', 'aria-pressed'],
})
for (const event of [
  'mouseover',
  'mouseout',
  'mousedown',
  'mouseup',
  'focusin',
  'focusout',
])
  document.addEventListener(event, watch, true)
