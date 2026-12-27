// sheets reads a Panorama style sheet, as the preview serves a built one, into
// rules whose selectors match the DOM stand-in's elements, and finds the
// declarations that win on each element, so the stand-in can write them
// through the same mapping inline styles use.

import { baseDefines } from './style/base-styles.js'
import { readValue } from './style/read-value.js'

/** Rule is one selector of a sheet's rule, with its declarations. */
export interface Rule {
  /** selector matches the stand-in's elements, as querySelectorAll takes it. */
  readonly selector: string
  /** specificity ranks the rule: ids, then classes, then panel types. */
  readonly specificity: number
  /**
   * needs are the classes and ids an element or those above it must have for
   * the rule to match, each as the stand-in's elements hold it.
   */
  readonly needs: readonly string[]
  /** declarations are the rule's properties, in kebab case, and values. */
  readonly declarations: readonly (readonly [string, string])[]
}

/**
 * parseSheet reads a sheet's rules in order. It substitutes each @define, the
 * sheet's own over the game's base defines, skips @import and @keyframes and
 * other at-rules, which the stand-in does not run, and drops !important, which
 * Panorama ignores. It keeps of each value what the game reads.
 */
export function parseSheet(source: string): Rule[] {
  // Take the defines out first, so a rule may use one defined below it; a
  // define's value reads the defines before it.
  const defines = new Map(base)
  const { text: held, restore } = holdStrings(source)
  const text = held
    .replace(/@import[^;]*;/g, '')
    .replace(
      /@define\s+([\w-]+)\s*:\s*([^;]*);/g,
      (_, name: string, value: string) => {
        defines.set(name, define(defines, value.trim()))
        return ''
      },
    )

  // Walk the top-level blocks, skipping at-rules with their nested blocks.
  const rules: Rule[] = []
  let start = 0
  for (let i = 0; i < text.length; i++) {
    if (text[i] !== '{') continue
    const prelude = text.slice(start, i).trim()
    let depth = 1
    let end = i + 1
    for (; end < text.length && depth > 0; end++) {
      if (text[end] === '{') depth++
      else if (text[end] === '}') depth--
    }
    const body = text.slice(i + 1, end - 1)
    start = i = end
    if (prelude.startsWith('@')) continue

    // Read the declarations, then give each selector of the list a rule.
    const declarations = body.split(';').flatMap((declaration) => {
      // Keep of each value what the game reads, or drop the declaration.
      const colon = declaration.indexOf(':')
      const name = declaration.slice(0, colon).trim().toLowerCase()
      const written = define(defines, declaration.slice(colon + 1))
        .replace(/!important/i, '')
        .trim()
      const value = written && readValue(name, restore(written))
      return colon > 0 && name && value ? [[name, value] as const] : []
    })
    for (const selector of prelude.split(',')) {
      const trimmed = selector.trim()
      if (!trimmed) continue
      const translated = translate(trimmed)
      rules.push({
        selector: restore(translated),
        specificity: specificity(trimmed),
        needs: needs(translated),
        declarations,
      })
    }
  }
  return rules
}

/**
 * holdStrings takes out a sheet's comments, and puts a number in the place of
 * what each pair of quotes holds, which may look like the end of a declaration
 * or a rule. restore puts it back.
 */
function holdStrings(source: string): {
  readonly text: string
  readonly restore: (value: string) => string
} {
  const strings: string[] = []
  const text = source.replace(
    /\/\*[\s\S]*?\*\/|"(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])*'/g,
    (found) => (found.startsWith('/') ? '' : `"${strings.push(found) - 1}"`),
  )
  const restore = (value: string) =>
    value.replace(/"(\d+)"/g, (kept, at: string) => strings[Number(at)] ?? kept)
  return { text, restore }
}

/**
 * base maps each of the game's base defines to its value, each value read
 * with the defines before it, as the game reads them.
 */
const base = new Map<string, string>()
for (const [name, value] of baseDefines) base.set(name, define(base, value))

/**
 * define substitutes defines' values for the names value uses as words. A
 * quoted string, a url() and a hex color are not names. A name may give the
 * color it stands for an opacity in hex, such as gold&90, which no other way
 * to write a color takes.
 */
function define(defines: ReadonlyMap<string, string>, value: string): string {
  return value.replace(
    /("[^"]*"|'[^']*'|url\([^)]*\)|#\w+)|([\w-]+)(&[\da-f]{2}\b)?/gi,
    (word, kept: string | undefined, name: string, opacity: string = '') => {
      if (kept) return kept
      const own = defines.get(name)
      if (own === undefined) return word
      return /^#[\da-f]{6}$/i.test(own) ? own + opacity.slice(1) : own + opacity
    },
  )
}

/**
 * translate writes a Panorama selector in the stand-in's terms: a panel type
 * becomes its p- class, an id its data-id attribute, and :disabled and
 * :selected the class and attribute the stand-in keeps them in. A pseudo-class
 * the stand-in has no state for stays, so the rule fails to match and drops.
 */
export function translate(selector: string): string {
  return selector
    .replace(/(^|[\s>+~(])([A-Z]\w*)/g, '$1.p-$2')
    .replace(/#([\w-]+)/g, '[data-id="$1"]')
    .replace(/:disabled\b/g, '.disabled')
    .replace(/:selected\b/g, '[aria-pressed="true"]')
}

/** needs returns the classes and ids a translated selector asks for. */
function needs(selector: string): string[] {
  return [
    ...selector
      .replace(/:not\([^)]*\)/g, '')
      .matchAll(/\.([\w-]+)|data-id="([\w-]+)"/g),
  ].map(([, name, id]) => name ?? `#${id}`)
}

/** specificity counts a selector's ids, classes and pseudo-classes, and types. */
export function specificity(selector: string): number {
  const ids = selector.match(/#[\w-]+/g)?.length ?? 0
  const classes = selector.match(/[.:][\w-]+/g)?.length ?? 0
  const types = selector.match(/(^|[\s>+~])[A-Za-z]\w*/g)?.length ?? 0
  return ids * 10000 + classes * 100 + types
}

/** Declared is a property's winning value so far and its rule's rank. */
interface Declared {
  readonly value: string
  readonly rank: number
}

/** Scope is a loaded sheet's rules and the element whose subtree they style. */
export interface Scope {
  readonly element: Element
  readonly rules: readonly Rule[]
}

/**
 * cascade returns the winning declarations on each element the scopes'
 * rules match, later scopes and rules winning ties. A selector the browser
 * cannot parse matches nothing.
 */
export function cascade(
  scopes: Iterable<Scope>,
): Map<Element, Map<string, string>> {
  // Take the classes and ids on the page once, since most of a large sheet's
  // rules, such as those of the game's own, name one no panel has.
  const present = new Set<string>()
  for (const { classList, dataset } of document.querySelectorAll<HTMLElement>(
    '[class]',
  )) {
    for (const name of classList) present.add(name)
    if (dataset.id) present.add(`#${dataset.id}`)
  }

  // Match the rest, scope by scope.
  const winners = new Map<Element, Map<string, Declared>>()
  let order = 0
  for (const { element, rules } of scopes) {
    for (const rule of rules) {
      // Rank by specificity, then by position across every scope.
      const rank = rule.specificity * 1e6 + order++
      if (!rule.needs.every((name) => present.has(name))) continue
      let matched: Element[]
      try {
        matched = [...element.querySelectorAll(rule.selector)]
        if (element.matches(rule.selector)) matched.push(element)
      } catch {
        continue
      }
      for (const each of matched) {
        let declared = winners.get(each)
        if (!declared)
          winners.set(each, (declared = new Map<string, Declared>()))
        for (const [name, value] of rule.declarations) {
          if ((declared.get(name)?.rank ?? -1) <= rank)
            declared.set(name, { value, rank })
        }
      }
    }
  }
  return new Map(
    [...winners].map(([element, declared]) => [
      element,
      new Map([...declared].map(([name, { value }]) => [name, value])),
    ]),
  )
}
