// The game's own English text, which the page answers from the local install
// by localization token.

/** texts holds the text of each token asked for, or null when it has none. */
const texts = new Map<string, string | null>()

/** asked holds the tokens the next request names. */
const asked = new Set<string>()

/** waiting holds what to run once the texts asked for have come. */
let waiting = new Set<() => void>()

/**
 * gameText returns the game's text for a token such as #hud_score, or
 * undefined while the page has not answered or when the game has none. Text
 * that comes later runs changed.
 */
export function gameText(
  token: string,
  changed?: () => void,
): string | undefined {
  // Answer from what the page has said.
  const name = /^#(\w+)$/.exec(token)?.[1]?.toLowerCase()
  if (!name) return undefined
  const text = texts.get(name)
  if (text !== undefined) return text ?? undefined

  // Ask for every token of the current task at once.
  if (!asked.size) queueMicrotask(() => void ask())
  asked.add(name)
  if (changed) waiting.add(changed)
  return undefined
}

/** ask fetches the text of the tokens asked for, then tells who waits. */
async function ask(): Promise<void> {
  // Take the tokens, and leave each without text until the page gives one, so
  // a page with none is asked once.
  const names = [...asked]
  asked.clear()
  const told = waiting
  waiting = new Set()
  const query = new URLSearchParams(names.map((name) => ['token', name]))
  const found = await fetch(`/text.json?${query.toString()}`)
    .then((answer) => (answer.ok ? answer.json() : {}))
    .catch(() => ({}))
  for (const name of names) {
    texts.set(name, (found as Record<string, string>)[name] ?? null)
  }
  for (const changed of told) changed()
}
