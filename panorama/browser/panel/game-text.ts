// The game's own English text, which the page answers from the local install
// by localization token or by hero.

/**
 * texts holds the text of each name asked for, a lowercase token or hero/<id>,
 * or null when the game has none.
 */
const texts = new Map<string, string | null>()

/** asked holds the names the next request asks for. */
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
  const name = /^#(\w+)$/.exec(token)?.[1]?.toLowerCase()
  return name ? read(name, changed) : undefined
}

/**
 * heroName returns the name of the hero with id, or undefined as gameText
 * does.
 */
export function heroName(id: number, changed?: () => void): string | undefined {
  return read(`hero/${id}`, changed)
}

/** read returns the text of name, asking the page for it the first time. */
function read(name: string, changed?: () => void): string | undefined {
  // Answer from what the page has said.
  const text = texts.get(name)
  if (text !== undefined) return text ?? undefined

  // Ask for every name of the current task at once.
  if (!asked.size) queueMicrotask(() => void ask())
  asked.add(name)
  if (changed) waiting.add(changed)
  return undefined
}

/** ask fetches the text of the names asked for, then tells who waits. */
async function ask(): Promise<void> {
  // Take the names, and leave each without text until the page gives one, so
  // a page with none is asked once.
  const names = [...asked]
  asked.clear()
  const told = waiting
  waiting = new Set()
  const query = new URLSearchParams(
    names.map((name) =>
      name.startsWith('hero/') ? ['hero', name.slice(5)] : ['token', name],
    ),
  )
  const found = await fetch(`/text.json?${query.toString()}`)
    .then((answer) => (answer.ok ? answer.json() : {}))
    .catch(() => ({}))
  for (const name of names) {
    texts.set(name, (found as Record<string, string>)[name] ?? null)
  }
  for (const changed of told) changed()
}
