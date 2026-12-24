// The loader puts a mod's own files into its panels: the layout a layout node
// names, with its data and the mod's routes, and the style sheets its root
// lists. A layout's script outlives nothing, so the loader tells each layout
// that it is leaving before its panel goes, tells them all when their data
// changed, and tells the host once a draw deleted any.

import { Kind, type Node } from '../../../../src/wasm/ui/ui.pb.js'
import {
  isRouteName,
  layoutDataAttribute,
  layoutDataChanged,
  layoutModAttribute,
  layoutNodeAttribute,
  layoutUnloadingAttribute,
  routeAttribute,
} from '../../wire/data.js'
import type { Drawn } from '../drawn.js'
import type { Painter } from '../look/paint.js'
import type { Panel, Panorama } from '../panel.js'
import {
  addonPlace,
  isAddonName,
  isLayoutPath,
  isSheetPath,
  type Layouts,
  sheetLayout,
} from './addon.js'

/** Sheet is one of a root's style sheets: its path and its layout's URL. */
export type Sheet = readonly [path: string, url: string]

/** LayoutLoader loads the files of each mod whose content the host reviewed. */
export class LayoutLoader {
  /** addons holds the content addon each mod's tree names, by mod. */
  private readonly addons = new Map<string, string>()

  /** routes holds each mod's routes, the value of each by name. */
  private readonly routes = new Map<string, ReadonlyMap<string, string>>()

  /** refused holds the files the loader has logged as not loaded. */
  private readonly refused = new Set<string>()

  /** unloaded records that this draw deleted a layout's panel. */
  private unloaded = false

  /** changed records that this draw changed a loaded layout's data or routes. */
  private changed = false

  constructor(
    private readonly panorama: Panorama,
    private readonly painter: Painter,
    private readonly layouts?: Layouts,
  ) {}

  /**
   * follow takes the addon a mod's tree names and the routes its nodes hold,
   * so a layout that loads now starts with them all. It returns the names of
   * the routes that changed.
   */
  follow(mod: string, addon: string, nodes: Iterable<Node>): string[] {
    // Read the routes the mod sends now.
    const routes = new Map<string, string>()
    for (const node of nodes) {
      if (node.kind === Kind.ROUTE && isRouteName(node.route ?? '')) {
        routes.set(node.route!, node.data ?? '')
      }
    }

    // Keep them, and name those that differ from the last draw's.
    const sent = this.routes.get(mod)
    this.routes.set(mod, routes)
    this.addons.set(mod, addon)
    return [...new Set([...(sent?.keys() ?? []), ...routes.keys()])].filter(
      (name) => sent?.get(name) !== routes.get(name),
    )
  }

  /** drop forgets the addon and the routes of a mod the screen left out. */
  drop(mod: string): void {
    this.routes.delete(mod)
    this.addons.delete(mod)
  }

  /**
   * layoutURL returns the URL of mod's layout at path, or null, logged once,
   * when the host gives none.
   */
  layoutURL(mod: string, path: string): string | null {
    const url = isLayoutPath(path)
      ? (this.layouts?.url(mod, path) ?? null)
      : null
    if (!url) this.refuse(mod, 'layout', path)
    return url
  }

  /** sheets returns the sheets of a root's paths that the host loads. */
  sheets(mod: string, paths: readonly string[]): Sheet[] {
    const layouts = this.layouts
    if (!layouts) return []
    return paths.filter(isSheetPath).flatMap((path): Sheet[] => {
      const url = layouts.url(mod, sheetLayout(path))
      if (url === null) this.refuse(mod, 'style sheet', path)
      return url === null ? [] : [[path, url]]
    })
  }

  /**
   * load loads the layout at url into the panel of node, with its data and the
   * mod's routes, or hands a loaded layout its new data, and reports whether
   * it is loaded. kept is the node as drawn before when it keeps its panel. A
   * layout whose addon has not mounted yet loads on a later draw.
   */
  load(
    mod: string,
    node: Node,
    panel: Panel,
    url: string,
    kept: Drawn | undefined,
  ): boolean {
    // Hand a loaded layout its new data.
    const data = node.data ?? ''
    if (kept?.loaded) {
      if (data !== kept.data) {
        panel.SetAttributeString(layoutDataAttribute, data)
        this.changed = true
      }
      return true
    }

    // Name the node and set its data before the layout's script reads them.
    panel.SetAttributeString(layoutModAttribute, mod)
    panel.SetAttributeString(layoutNodeAttribute, node.id ?? '')
    panel.SetAttributeString(layoutDataAttribute, data)
    for (const [name, value] of this.routes.get(mod) ?? []) {
      panel.SetAttributeString(routeAttribute(name), value)
    }
    const loaded = panel.BLoadLayout(url, false, false)
    if (!loaded) {
      this.panorama.Msg(
        `[Modlock] ${mod} layout ${node.layout ?? ''} is unavailable`,
      )
    }
    return loaded
  }

  /**
   * loadSheets loads each of a new root's sheets: the first into the root's
   * panel, each later one into a panel nested in the one before. It returns
   * the nested panels, which pass the pointer through. A sheet the game cannot
   * load leaves the panels drawn with their own styles.
   */
  loadSheets(mod: string, root: Panel, sheets: readonly Sheet[]): Panel[] {
    const nested: Panel[] = []
    let into = root
    for (const [index, [path, url]] of sheets.entries()) {
      if (index !== 0) {
        into = this.panorama.CreatePanel('Panel', into, 'ModlockUiSheet')
        nested.push(into)
      }
      if (!into.BLoadLayout(url, false, false)) {
        this.panorama.Msg(`[Modlock] ${mod} style sheet ${path} is unavailable`)
      }
      if (into !== root) {
        into.hittest = false
        this.painter.write(into, 'width', '100%')
        this.painter.write(into, 'height', '100%')
      }
    }
    return nested
  }

  /**
   * image returns an image's path with mod's content addon in place of
   * {addon}, or no image when the path names the addon and none is known.
   */
  image(mod: string, path: string): string {
    if (!path.includes(addonPlace)) {
      return path
    }
    const addon = this.layouts
      ? this.layouts.addon(mod)
      : this.addons.get(mod) || null
    return addon && isAddonName(addon) ? path.split(addonPlace).join(addon) : ''
  }

  /**
   * sendRoutes hands the mod's routes named in changed to each layout in drawn
   * that was loaded before this draw, an empty value for one the mod no longer
   * sends.
   */
  sendRoutes(
    mod: string,
    changed: readonly string[],
    previous: ReadonlyMap<string, Drawn>,
    drawn: ReadonlyMap<string, Drawn>,
  ): void {
    if (changed.length === 0) return
    const routes = this.routes.get(mod)
    for (const [id, { panel }] of drawn) {
      const before = previous.get(id)
      if (!before?.loaded || before.panel !== panel) continue
      for (const name of changed) {
        panel.SetAttributeString(routeAttribute(name), routes?.get(name) ?? '')
      }
      this.changed = true
    }
  }

  /**
   * notifyUnloading marks each live loaded layout in nodes as unloading and
   * wakes the layout library at once, before DeleteAsync invalidates the
   * panel or its ancestor. ../../../LayoutUnload.tla checks this lifecycle and
   * names the client behavior it assumes.
   */
  notifyUnloading(nodes: Iterable<Drawn>): void {
    let marked = false
    for (const each of nodes) {
      if (isLive(each)) {
        each.unloading = true
        each.panel.SetAttributeString(layoutUnloadingAttribute, '1')
        marked = true
      }
    }
    if (marked) this.wake()
  }

  /** deleted notes that this draw deleted the panels of nodes. */
  deleted(nodes: Iterable<Drawn>): void {
    for (const each of nodes) this.unloaded ||= each.layout !== null
  }

  /**
   * finish tells the layouts to read again once a draw changed what one of
   * them reads, and lets the host bind its keys again once layouts are gone.
   */
  finish(): void {
    if (this.changed) {
      this.changed = false
      this.wake()
    }
    if (this.unloaded) {
      this.unloaded = false
      this.layouts?.unloaded()
    }
  }

  /** wake plays the event that makes every layout read its panel again. */
  private wake(): void {
    this.panorama.DispatchEvent('PlaySoundEffect', layoutDataChanged)
  }

  /**
   * refuse logs once that the host gave mod's file at path, of the given kind,
   * no URL, so the panel draws empty.
   */
  private refuse(mod: string, kind: string, path: string): void {
    const file = `${mod}/${path}`
    if (this.refused.has(file)) return
    this.refused.add(file)
    this.panorama.Msg(`[Modlock] ${mod} ${kind} ${path} has no content to load`)
  }
}

/** isLive reports whether a node holds a loaded layout not yet told it is leaving. */
function isLive(node: Drawn): boolean {
  return node.loaded && !node.unloading && node.panel.IsValid()
}

/**
 * subtree returns every live loaded layout in previous whose panel is root's
 * or descends from it, including through nested sheet panels.
 */
export function subtree(
  previous: ReadonlyMap<string, Drawn>,
  root: Drawn,
): Drawn[] {
  // Only live layouts need a notice.
  const live = [...previous.values()].filter(isLive)
  if (live.length === 0) {
    return []
  }

  // Map each drawn panel and nested sheet panel to its parent panel.
  const parents = new Map<Panel, Panel>()
  for (const each of previous.values()) {
    parents.set(each.panel, each.parent)
    let host = each.panel
    for (const sheet of each.nested) {
      parents.set(sheet, host)
      host = sheet
    }
  }

  // Keep only the layouts hanging at or under root's panel.
  return live.filter((each) => {
    for (let at: Panel | undefined = each.panel; at; at = parents.get(at)) {
      if (at === root.panel) {
        return true
      }
    }
    return false
  })
}
