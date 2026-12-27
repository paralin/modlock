// The preview page loads a layout and its sheets and scripts from the page's
// own paths, binds its event attributes in its own script scope, and reads
// back the press a script sends as the console command actionCommand writes,
// to send it to modlock dev.

/** LayoutPress is a press a layout's script sent from its node. */
export interface LayoutPress {
  readonly mod: string
  readonly node: string
  readonly action: string
  readonly payload: string
}

/**
 * layoutPress reads the press in a modlockaction console command, with its
 * payload decoded to text, or returns undefined for any other command and for
 * a payload that is not base64url of UTF-8.
 */
export function layoutPress(line: string): LayoutPress | undefined {
  // Split the command into its words.
  const [name, mod, node, action, encoded, ...rest] = line.split(' ')
  if (name !== 'modlockaction' || !mod || !node || !action || rest.length) {
    return undefined
  }
  if (encoded === undefined) return { mod, node, action, payload: '' }

  // Decode the payload's base64url, then its UTF-8.
  if (!/^[\w-]+$/.test(encoded)) return undefined
  try {
    const binary = atob(encoded.replace(/-/g, '+').replace(/_/g, '/'))
    const bytes = Uint8Array.from(binary, (each) => each.charCodeAt(0))
    const payload = new TextDecoder('utf-8', { fatal: true }).decode(bytes)
    return { mod, node, action, payload }
  } catch {
    return undefined
  }
}

/**
 * layoutPath returns the page path of a layout, from a page path or a game
 * path such as file://{resources}/layout/mod/board.xml, or '' if the page
 * does not serve it.
 */
export function layoutPath(url: string): string {
  if (url.startsWith('/')) return url
  const match =
    /^(?:s2r:\/\/panorama|file:\/\/\{resources\})\/layout\/(.+\.xml)(\?.*)?$/.exec(
      url,
    )
  return match ? `/layout/${match[1]}${match[2] ?? ''}` : ''
}

/**
 * layoutFile is the game path Panorama's layoutfile reports for a layout the
 * page serves at path.
 */
export function layoutFile(path: string): string {
  return `file://{resources}${path.replace(/\?.*$/, '')}`
}

/**
 * sheetPath returns the page path of a sheet a layout includes by its game
 * path: <addon>/<path>.css for a mod's, or the name alone for one of the
 * game's own. It returns '' for a sheet the page does not serve.
 */
export function sheetPath(src: string): string {
  const match =
    /^(?:s2r:\/\/panorama|file:\/\/\{resources\})\/styles\/(.+)\.v?css$/.exec(
      src,
    )
  return match ? `${match[1]}.css` : ''
}

/**
 * scriptPath returns the page path of a script a layout includes by its game
 * path, with build's query, or '' for one the page does not serve. The layout
 * library is the page's own copy.
 */
export function scriptPath(src: string, build: string): string {
  const match =
    /^(?:s2r:\/\/panorama|file:\/\/\{resources\})\/scripts\/([^/]+\/.+)\.v?js$/.exec(
      src,
    )
  if (match?.[1] === 'modlock/layout') return '/layout.js'
  return match ? `/scripts/${match[1]}.js${build}` : ''
}

/** PanelEventCall is one panel event an event attribute dispatches. */
export interface PanelEventCall {
  readonly event: string
  readonly values: readonly string[]
}

/**
 * panelEvents reads an event attribute written in Panorama's panel event
 * syntax, such as onmouseover="UIShowTextTooltip( #Hint )", into the events
 * it dispatches in order, or returns null for code in any other form. Each
 * call's values are bare words or quoted strings separated by commas; the
 * calls are separated by semicolons.
 */
export function panelEvents(code: string): PanelEventCall[] | null {
  const calls: PanelEventCall[] = []
  for (const statement of code.split(';')) {
    // Skip the empty statement after a trailing semicolon.
    const text = statement.trim()
    if (!text) continue
    const match = /^([A-Za-z_]\w*)\s*\(([^()]*)\)$/.exec(text)
    if (!match) return null

    // Read each value, unquoting a quoted one.
    const values: string[] = []
    const list = match[2]!.trim()
    if (list) {
      for (const raw of list.split(/,(?=(?:[^'"]|'[^']*'|"[^"]*")*$)/)) {
        const value = raw.trim()
        const quoted = /^(['"])(.*)\1$/.exec(value)
        values.push(quoted ? quoted[2]! : value)
      }
    }
    calls.push({ event: match[1]!, values })
  }
  return calls.length ? calls : null
}

/**
 * Compile turns the code of a layout's event attribute, such as
 * onactivate="RollDice()", into a handler that runs it in the layout's script
 * scope.
 */
export type Compile = (code: string) => () => void

/**
 * LayoutScope binds the event attributes of one loaded layout, its snippets
 * included, in that layout's own script scope, so a nested layout's
 * onactivate calls its own script's functions and never the outer layout's.
 * An event bound before the layout's scripts have run waits, and the waiting
 * events bind in order when ready gives the scope; a later event binds at
 * once.
 */
export class LayoutScope {
  private compile?: Compile
  private waiting: (() => void)[] = []

  /** bind gives set the handler for code once the scope is ready. */
  bind(code: string, set: (handler: () => void) => void): void {
    if (this.compile) set(this.compile(code))
    else this.waiting.push(() => this.bind(code, set))
  }

  /**
   * ready sets the compile of the layout's script scope and binds every
   * waiting event. The scope is set once; a later call changes nothing.
   */
  ready(compile: Compile): void {
    // Keep the first scope, since the layout's scripts run once.
    if (this.compile) return
    this.compile = compile

    // Bind the events the layout's panels and snippets queued.
    const waiting = this.waiting
    this.waiting = []
    for (const each of waiting) each()
  }
}
