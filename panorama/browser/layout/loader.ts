import { control } from '../panel/controls.js'
import { DomPanel } from '../panel/panel.js'
import { tooltipEvents } from '../popup/tooltips.js'
import { parseSheet, type Rule } from '../sheets.js'
import { addSheet } from '../style/loaded-sheets.js'
import { camel, kebab } from '../style/names.js'
import { readValue, split } from '../style/read-value.js'
import {
  type Compile,
  layoutFile,
  layoutPath,
  LayoutScope,
  panelEvents,
  scriptPath,
  sheetPath,
} from './layouts.js'

/**
 * nonPanels are the layout elements that hold a panel's resources rather than
 * panels.
 */
const nonPanels = new Set(['styles', 'scripts', 'snippets'])

/**
 * Loaded is a layout a panel loaded: its named snippet roots and the scope its
 * event attributes bind in.
 */
interface Loaded {
  readonly snippets: ReadonlyMap<string, Element>
  readonly scope: LayoutScope
}

/**
 * LayoutLoader loads the layouts the page serves into its panels, with their
 * style sheets and scripts.
 */
export class LayoutLoader {
  /** loaded holds the layout each panel last loaded. */
  private readonly loaded = new WeakMap<DomPanel, Loaded>()

  /**
   * dispatch sends an event on a panel, as an event attribute that names one
   * does. context returns the $ the scripts of a layout see in the panel it
   * loads into.
   */
  constructor(
    private readonly dispatch: (
      event: string,
      panel: DomPanel,
      values: readonly unknown[],
    ) => void,
    private readonly context: (panel: DomPanel) => unknown,
  ) {}

  /** load loads the layout at url into panel, as BLoadLayout describes. */
  load(panel: DomPanel, url: string): boolean {
    // Resolve the page path to fetch, and report the layout's game path.
    const path = layoutPath(url)
    if (!path) return false
    panel.layoutfile = layoutFile(path)
    void fetchOnce(path, (text) =>
      new DOMParser().parseFromString(text, 'text/xml'),
    )
      .then((layout) => {
        // Keep the layout's snippets and the scope its events bind in.
        if (!panel.IsValid()) return
        const root = layout.documentElement
        const scope = new LayoutScope()
        this.loaded.set(panel, { snippets: readSnippets(root), scope })

        // Style the panel, then build its panels, then run its scripts
        // over them.
        for (const child of root.children)
          if (child.tagName.toLowerCase() === 'styles')
            loadSheets(panel, child, url)
        const top = [...root.children].find(
          (child) => !nonPanels.has(child.tagName.toLowerCase()),
        )
        if (top)
          this.build(panel, top, scope, new Set(Object.keys(panel.style)))
        this.runScripts(panel, root, url, scope)
      })
      .catch((error: unknown) => console.debug(`layout ${url}:`, error))
    return true
  }

  /**
   * loadSnippet loads the named snippet of the nearest layout loaded into
   * panel or one above it, as BLoadLayoutSnippet describes.
   */
  loadSnippet(panel: DomPanel, name: string): boolean {
    for (const each of panel.ancestors()) {
      const layout = this.loaded.get(each)
      const source = layout?.snippets.get(name)
      if (!layout || !source) continue
      this.build(panel, source, layout.scope)
      return true
    }
    return false
  }

  /**
   * build gives panel a layout element's attributes, except the style
   * properties in kept, binding its event attributes in scope, then adds a
   * panel for each of its child elements.
   */
  private build(
    panel: DomPanel,
    source: Element,
    scope: LayoutScope,
    kept = new Set<string>(),
  ) {
    // An event attribute, such as onactivate="RollDice()", is a handler; any
    // other describes the panel.
    for (const { name, value } of source.attributes) {
      if (/^on[a-z]+$/i.test(name)) {
        this.bindEvent(panel, name.toLowerCase(), value, scope)
      } else {
        setAttribute(panel, name, value, kept)
      }
    }

    // Build the panels inside it.
    for (const child of source.children) {
      if (nonPanels.has(child.tagName.toLowerCase())) continue
      const properties: Record<string, string> = {}
      for (const { name, value } of child.attributes) properties[name] = value
      const inner = new DomPanel(
        child.tagName,
        child.getAttribute('id') ?? '',
        control(child.tagName, properties),
      )
      inner.SetParent(panel)
      this.build(inner, child, scope)
    }
  }

  /**
   * bindEvent runs an event attribute's code in the layout's script scope. One
   * that names tooltip events, such as
   * onmouseover="UIShowTextTooltip( #Hint )", dispatches them on this panel.
   */
  private bindEvent(
    panel: DomPanel,
    event: string,
    code: string,
    scope: LayoutScope,
  ) {
    // Leave anything but tooltip events to the layout's scripts.
    const calls = panelEvents(code)
    if (!calls?.every((call) => tooltipEvents.has(call.event))) {
      scope.bind(code, (handler) => panel.SetPanelEvent(event, handler))
      return
    }

    // Dispatch each tooltip event in turn.
    panel.SetPanelEvent(event, () => {
      for (const call of calls) this.dispatch(call.event, panel, call.values)
    })
  }

  /**
   * runScripts runs the scripts a layout's scripts elements include, fetched
   * from the page beside the layout at url, in order and in one scope, as the
   * game runs a layout's scripts in one context: the layout library's Modlock
   * is the next script's. It then readies the layout's event scope. A script
   * the page does not serve leaves the rest unrun, since a later one leans on
   * it, and a layout whose scripts do not run binds its events with $ alone.
   */
  private runScripts(
    panel: DomPanel,
    root: Element,
    url: string,
    scope: LayoutScope,
  ) {
    // Find the page path of each script the layout includes.
    const build = new URL(url, location.href).search
    const paths = [...root.children]
      .filter((child) => child.tagName.toLowerCase() === 'scripts')
      .flatMap((scripts) => [...scripts.children])
      .map((include) => scriptPath(include.getAttribute('src') ?? '', build))
    const $ = this.context(panel)
    if (paths.some((path) => path === '')) {
      console.debug(`layout ${url}: a script the page cannot load`)
      scope.ready(compileIn([], $))
      return
    }

    // Run them once all have loaded, and bind the events in their scope.
    void Promise.all(paths.map((path) => fetchOnce(path, (text) => text)))
      .then((sources) => {
        if (panel.IsValid()) scope.ready(compileIn(sources, $))
      })
      .catch((error: unknown) => {
        console.debug(`layout ${url}:`, error)
        scope.ready(compileIn([], $))
      })
  }
}

/**
 * setAttribute gives panel one attribute of its layout element, except the
 * style properties in kept. One the stand-in does not draw is dropped.
 */
function setAttribute(
  panel: DomPanel,
  name: string,
  value: string,
  kept: ReadonlySet<string>,
): void {
  switch (name) {
    case 'class':
      for (const each of value.split(/\s+/)) if (each) panel.AddClass(each)
      break
    case 'style':
      for (const declaration of split(value, ';')) {
        const [property = '', ...rest] = declaration.split(':')
        const key = camel(property.trim())
        const read = readValue(kebab(key), rest.join(':').trim())
        if (key && !kept.has(key) && read !== null) panel.style[key] = read
      }
      break
    case 'text':
      panel.text = value
      break
    case 'html':
      panel.html = value !== 'false'
      break
    case 'src':
      panel.SetImage(value)
      break
    case 'heroid':
      panel.SetHeroID(Number(value))
      break
    case 'scaling':
    case 'heroimagestyle':
      panel[name] = value
      break
    case 'heroname':
      panel.heroname = value
      break
    case 'steamid':
      panel.steamid = value
      break
    case 'hittest':
    case 'visible':
    case 'enabled':
      panel[name] = value !== 'false'
      break
    case 'draggable':
      panel.SetDraggable(value !== 'false')
      break
  }
}

/**
 * loadSheets styles panel's subtree with each sheet a layout's styles element
 * includes, fetched from the page beside the layout at url.
 */
function loadSheets(panel: DomPanel, styles: Element, url: string): void {
  const build = new URL(url, location.href).search
  for (const include of styles.children) {
    const path = sheetPath(include.getAttribute('src') ?? '')
    if (!path) continue
    void fetchSheet(`/styles/${path}${build}`).then((rules) => {
      if (panel.IsValid()) addSheet(panel.element, rules)
    })
  }
}

/**
 * readSnippets returns the named snippet roots under a layout's snippets
 * elements. A snippet's first panel describes the panel that loads it.
 */
function readSnippets(root: Element): Map<string, Element> {
  const snippets = new Map<string, Element>()
  for (const child of root.children) {
    if (child.tagName.toLowerCase() !== 'snippets') continue
    for (const snippet of child.children) {
      if (snippet.tagName.toLowerCase() !== 'snippet') continue
      const name = snippet.getAttribute('name')
      const top = [...snippet.children].find(
        (el) => !nonPanels.has(el.tagName.toLowerCase()),
      )
      if (name && top) snippets.set(name, top)
    }
  }
  return snippets
}

/**
 * compileIn runs a layout's scripts in one scope with $ as their Panorama,
 * and returns the compile that runs an event attribute's code in that scope,
 * where it sees the functions the scripts declared. A script that throws
 * leaves a scope that holds only $.
 */
function compileIn(sources: readonly string[], $: unknown): Compile {
  // A mod's layout script is code by design; the page runs what the game
  // would, and its last line hands back the scope's own eval.
  // oxlint-disable-next-line typescript/no-implied-eval
  const run = new Function(
    '$',
    '__modlockScope',
    `${sources.join('\n;\n')}\n;\n__modlockScope((code) => () => eval(code))`,
  ) as (panorama: unknown, scope: (compile: Compile) => void) => void
  let compile: Compile | undefined
  try {
    run($, (scoped) => {
      compile = scoped
    })
  } catch (error: unknown) {
    console.debug('layout script:', error)
  }
  return compile ?? compileIn([], $)
}

/**
 * fetched holds each page path's parsed answer, so every panel that loads
 * the same layout or sheet shares one fetch, and a panel loaded again, such as
 * a screen drawn anew, gets it before the browser paints. A path carries its
 * build, so a new build fetches anew; a failed fetch leaves the cache, so a
 * later load tries again.
 */
const fetched = new Map<string, Promise<unknown>>()
function fetchOnce<T>(path: string, parse: (text: string) => T): Promise<T> {
  let answer = fetched.get(path) as Promise<T> | undefined
  if (!answer) {
    answer = fetch(path).then(async (response) => {
      if (!response.ok) throw new Error(await response.text())
      return parse(await response.text())
    })
    fetched.set(path, answer)
    answer.catch(() => fetched.delete(path))
  }
  return answer
}

/** fetchSheet returns a sheet's rules; one that fails to load has none. */
function fetchSheet(path: string): Promise<Rule[]> {
  return fetchOnce(path, parseSheet).catch((error: unknown) => {
    console.debug(`style sheet ${path}:`, error)
    return []
  })
}
