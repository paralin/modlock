// A mod's content addon holds its layouts, style sheets and images. The
// screen that names them comes from the game server, so a path is checked
// before it is joined to anything.

import type { Screen } from '../../../../src/wasm/ui/ui.pb.js'

/**
 * Layouts lets a host load the layouts of mods whose content it has reviewed.
 * A layout's script runs in the player's game, so only a host that checked
 * the mod's addon passes one.
 */
export interface Layouts {
  /**
   * url returns the URL of mod's layout at path, a path isLayoutPath accepts,
   * or null when the host does not load that mod's layouts.
   */
  url(mod: string, path: string): string | null
  /**
   * addon returns the name of the content addon that holds mod's files, which
   * an image names as {addon}, or null when the host does not know it.
   */
  addon(mod: string): string | null
  /**
   * unloaded runs after the drawing deletes one or more layouts' panels. A
   * layout's key binds replaced the host's for the whole game process, so the
   * host binds its keys again.
   */
  unloaded(): void
}

/**
 * AddonLayouts loads each mod's layouts from the content addon its tree names,
 * the one a Modlock session mounted: follow it to each screen before drawing
 * the screen. A mod whose tree names no addon has no layouts to load.
 */
export class AddonLayouts implements Layouts {
  /** addons holds the content addon each mod's tree last named, by mod. */
  private readonly addons = new Map<string, string>()

  /** follow records the addon each of screen's trees names. */
  follow(screen: Screen | null): void {
    for (const tree of screen?.trees ?? []) {
      this.addons.set(tree.mod ?? '', tree.addon ?? '')
    }
  }

  url(mod: string, path: string): string | null {
    const addon = this.addons.get(mod)
    return addon ? addonLayout(addon, path) : null
  }

  addon(mod: string): string | null {
    return this.addons.get(mod) || null
  }

  unloaded(): void {}
}

/**
 * addonLayout returns the URL of the layout at path, a path isLayoutPath
 * accepts, inside the content addon addon, where the build writes it.
 */
export function addonLayout(addon: string, path: string): string {
  return `file://{resources}/layout/${addon}/${path}`
}

/**
 * isLayoutPath reports whether path names a layout inside a mod's addon: one
 * or more segments of letters, digits, '_', '-' and '.', none of them "..",
 * ending in ".xml". The screen comes from the game server, so the drawing
 * checks the path before a host joins it to the addon's layout directory.
 */
export function isLayoutPath(path: string): boolean {
  return isAddonPath(path, '.xml')
}

/**
 * isSheetPath reports whether path names a style sheet inside a mod's addon,
 * as isLayoutPath does a layout, ending in ".css".
 */
export function isSheetPath(path: string): boolean {
  return isAddonPath(path, '.css')
}

/**
 * sheetLayout is the path of the layout the build writes beside the sheet at
 * path, which includes the sheet and nothing else.
 */
export function sheetLayout(path: string): string {
  return `${path}.xml`
}

/** isAddonPath reports whether path names a file ending in extension inside an addon. */
function isAddonPath(path: string, extension: string): boolean {
  return (
    path.endsWith(extension) &&
    path.split('/').every((part) => /^[\w.-]+$/.test(part) && part !== '..')
  )
}

/** addonPlace is the place in an image's path that names the mod's addon. */
export const addonPlace = '{addon}'

/**
 * isAddonName reports whether name can name a content addon: one path
 * segment of letters, digits, '_', '-' and '.', other than "..".
 */
export function isAddonName(name: string): boolean {
  return /^[\w.-]+$/.test(name) && name !== '..'
}
