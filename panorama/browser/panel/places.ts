// A label's text holds places its panel's dialog variables fill.

/**
 * placePattern matches a dialog variable place in a label's text: {s:name},
 * {d:name} and {f:name} for a string, integer and float, and {g:kind:name}
 * for a value the game formats as kind, such as a hero's name.
 */
const placePattern = /\{([sdf]|g:[^:}]+):([^}]+)\}/g

/**
 * fillPlaces returns source with each dialog variable place filled from the
 * value lookup gives its name. A {g:kind:name} place shows kind and the value,
 * since the page has no game text, and a place whose name has no value stays
 * as written.
 */
export function fillPlaces(
  source: string,
  lookup: (name: string) => string | undefined,
): string {
  return source.replace(placePattern, (place, kind: string, name: string) => {
    // Fill the place by its kind, or keep it when its name has no value.
    const value = lookup(name)
    if (value === undefined) return place
    if (kind === 'g:citadel_hero_name') return `hero ${value}`
    if (kind.startsWith('g:')) return `${kind.slice(2)} ${value}`
    return value
  })
}

/**
 * localize returns what the page shows for a localization token, since it has
 * no game text: the token with its places filled, or, for a token with no
 * places such as #hud_score, the token followed by the panel's own values, so
 * the preview still shows the score.
 */
export function localize(
  token: string,
  own: Readonly<Record<string, string>>,
  lookup: (name: string) => string | undefined,
): string {
  if (new RegExp(placePattern.source).test(token)) {
    return fillPlaces(token, lookup)
  }
  const values = Object.values(own)
  return values.length ? `${token} ${values.join(' ')}` : token
}
