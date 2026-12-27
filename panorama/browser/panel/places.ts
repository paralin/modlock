// A label's text holds places its panel's dialog variables fill.

/** Value is what a dialog variable holds: text, or a number for the game. */
export type Value = string | number

/** Lookup returns the value a dialog variable has, if any. */
type Lookup = (name: string) => Value | undefined

/**
 * Format returns what the game shows for a value in a {g:kind:name} place, or
 * undefined for a kind the page has no words for.
 */
export type Format = (kind: string, value: Value) => string | undefined

/**
 * placePattern matches a dialog variable place in a label's text: {s:name},
 * {d:name}, {i:name} and {f:name} for a string, integer and float, and
 * {g:kind:name} for a value the game formats as kind, such as a hero's name.
 */
const placePattern = /\{([sdif]|g:[^:}]+):([^}]+)\}/g

/**
 * fillPlaces returns source with each dialog variable place filled from the
 * value lookup gives its name, or by missing, given the place, where the name
 * has none. A {g:kind:name} place shows what format makes of its value, or
 * else the kind and the value.
 */
export function fillPlaces(
  source: string,
  lookup: Lookup,
  format: Format = () => undefined,
  missing: (place: string) => string = (place) => place,
): string {
  return source.replace(placePattern, (place, kind: string, name: string) => {
    // Fill the place by its kind.
    const value = lookup(name)
    if (value === undefined) return missing(place)
    if (!kind.startsWith('g:')) return String(value)
    const formatter = kind.slice(2)
    return format(formatter, value) ?? `${formatter} ${value}`
  })
}

/**
 * localize returns what the page shows for a localization token the game has
 * no text for: the token with its places filled, or, for a token with no
 * places such as #hud_score, the token followed by the panel's own values, so
 * the preview still shows the score.
 */
export function localize(
  token: string,
  own: Readonly<Record<string, Value>>,
  lookup: Lookup,
  format?: Format,
): string {
  if (new RegExp(placePattern.source).test(token)) {
    return fillPlaces(token, lookup, format)
  }
  const values = Object.values(own)
  return values.length ? `${token} ${values.join(' ')}` : token
}
