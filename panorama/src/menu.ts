// A menu's open state belongs to the renderer, not to the tree that describes
// its content. In particular, an ordinary redraw cannot undo a dismissal.
// MenuQueue.tla models the one request that waits while something blocks it,
// and MenuSurface.tla the surface that holds the cursor. Menus never touches a
// panel: the drawing shows its views and moves the keyboard for it.

import { type Menu, MenuMode } from '../../src/wasm/ui/ui.pb.js'
import type { Agenda } from './agenda.js'

/** MenuHost reads the stock HUD and grants the menu its share of the cursor. */
export interface MenuHost {
  allowed(): boolean
  stock(): 'escape' | 'other' | null
  capture(open: boolean): void
  resume(): void
}

/** Surface is one mounted menu. */
export interface Surface {
  readonly mod: string
  readonly id: string
  mode: MenuMode
  priority: number
  /** request is the newest open request the menu has taken. */
  request: number
  /** epoch counts the times the menu closed, which retires its callbacks. */
  epoch: number
  /** initial is the node that takes the keyboard as the menu opens. */
  initial: string | null
}

/** MenuPort is how the menus reach their panels. */
export interface MenuPort {
  /** live reports whether surface's panel is still there. */
  live(surface: Surface): boolean
  /** show draws whether surface is open. */
  show(surface: Surface): void
  /** focus gives surface the keyboard, and blur takes back what it holds. */
  focus(surface: Surface): void
  blur(surface: Surface): void
}

/** followTick is how often a menu that holds or waits reads the stock HUD. */
const followTick = 0.05

/** maxRequests is how many menus' open requests outlive their panels. */
const maxRequests = 512

/** Menus gives at most one live surface the local cursor and keyboard. */
export class Menus {
  /** surfaces holds the menus of the last draw, and next those of this one. */
  private surfaces = new Set<Surface>()
  private next = new Set<Surface>()
  private active: Surface | undefined
  private held = false
  /** requested is this draw's open request, and pending the one that waits. */
  private requested: Surface | undefined
  private pending: Surface | undefined

  /**
   * requests keeps recent open requests after their panel or screen is gone,
   * so a repeated snapshot cannot bring one back, even after the relay drops.
   */
  private readonly requests = new Map<string, number>()

  constructor(
    private readonly agenda: Agenda<unknown>,
    private readonly port: MenuPort,
    private readonly host?: MenuHost,
  ) {}

  /** mount draws a menu. It keeps old, the surface its panel had, if any. */
  mount(
    mod: string,
    id: string,
    menu: Menu,
    old: Surface | undefined,
  ): Surface {
    // Keep the local state until the panel is replaced.
    const key = `${mod}/${id}`
    const mode = menu.mode ?? MenuMode.MANUAL
    const request = this.requests.get(key) ?? 0
    const surface = old ?? {
      mod,
      id,
      mode,
      priority: 0,
      request,
      epoch: 0,
      initial: null,
    }

    // A mode change ends capture without treating a held key as a new press.
    if (surface.mode !== mode) {
      this.cancel(surface)
      surface.mode = mode
    }
    surface.priority = menu.priority ?? 0
    surface.initial = null
    this.next.add(surface)

    // Consume each open request once; finish decides whether it waits.
    if ((menu.openRequest ?? 0) <= surface.request) return surface
    surface.request = menu.openRequest!
    this.requests.delete(key)
    this.requests.set(key, surface.request)
    if (this.requests.size > maxRequests) {
      this.requests.delete(this.requests.keys().next().value!)
    }

    // Replacing a panel is a close, even if a redraw delivered a request.
    const last = [...this.surfaces].find((s) => s.mod === mod && s.id === id)
    if (!last || last === surface) {
      this.requested = this.requested ? keep(surface, this.requested) : surface
    }
    return surface
  }

  /** finish drops the surfaces that the draw left out. */
  finish(): void {
    // A menu the drawing left out is withdrawn, so its waiting request goes too.
    if (this.active && !this.next.has(this.active)) this.hide()
    if (this.pending && !this.next.has(this.pending)) this.pending = undefined
    this.surfaces = this.next
    this.next = new Set()

    // This drawing's request joins the slot, and opens unless outranked.
    const { requested } = this
    this.requested = undefined
    if (requested) {
      this.pending = this.pending ? keep(requested, this.pending) : requested
    }
    this.flush()
  }

  /** isOpen reports whether surface holds the cursor. */
  isOpen(surface: Surface): boolean {
    return this.active === surface
  }

  /** accepts reports whether a descendant can send input now. */
  accepts(surface: Surface): boolean {
    return this.isOpen(surface) && this.available()
  }

  /** scoreboard takes the game's bound action, not a physical key. */
  scoreboard(pressed: boolean): void {
    // A key still held after dismissal cannot reopen the surface.
    if (pressed === this.held) return
    this.held = pressed
    const { active } = this
    if (!pressed) {
      if (active?.mode === MenuMode.HOLD) this.dismiss()
      return
    }

    // The key closes a menu it toggles, and opens the first that takes it.
    if (!this.available()) return
    if (active) {
      if (active.mode === MenuMode.TOGGLE) this.dismiss()
      return
    }
    const first = [...this.surfaces].find((s) => s.mode !== MenuMode.MANUAL)
    if (first) this.open(first)
  }

  /** open gives surface the cursor, if it lives and no stock overlay has it. */
  open(surface: Surface): void {
    // Close the open menu first, so its focus goes back before this one takes
    // it.
    if (!this.port.live(surface) || !this.available() || this.isOpen(surface)) {
      return
    }
    this.hide()
    this.active = surface
    this.port.show(surface)
    this.host?.capture(true)
    this.port.focus(surface)
    this.follow()
  }

  /** cancel dismisses surface if it is open, and reports whether it did. */
  cancel(surface: Surface): boolean {
    if (!this.isOpen(surface)) return false
    const handled = this.available()
    this.dismiss()
    return handled
  }

  /** close drops the waiting request and hides the open surface. */
  close(): void {
    this.pending = undefined
    this.hide()
  }

  private dismiss(): void {
    // A dismissal frees the cursor for the request that waited behind it.
    this.hide()
    this.flush()
  }

  private hide(): void {
    // Retire all callbacks from this open, then return only the focus the
    // menu owned.
    const { active } = this
    if (!active) return
    this.active = undefined
    active.epoch++
    this.port.blur(active)
    this.port.show(active)
    this.host?.capture(false)
  }

  private available(): boolean {
    return (this.host?.allowed() ?? true) && !this.host?.stock()
  }

  private flush(): void {
    // Open the waiting request once nothing outranks it.
    const { active, pending } = this
    if (pending && this.available() && !(active && outranks(active, pending))) {
      this.pending = undefined
      this.open(pending)
    }
    this.follow()
  }

  /**
   * follow reads the stock HUD again while a menu holds the cursor or a
   * request waits for the HUD to let go of it.
   */
  private follow(): void {
    const { host } = this
    if (!host || !(this.active || this.pending)) return
    this.agenda.repeat(this, followTick, () => {
      // Read the overlay on each tick, since the game sends no event for it.
      const { active } = this
      const stock = active ? host.stock() : null
      const live = active && host.allowed() && this.port.live(active)
      if (active && (!live || stock)) {
        this.hide()
        // Escape may go straight to the HUD when no descendant has focus.
        if (live && stock === 'escape') host.resume()
      }
      this.flush()
      return !!(this.active || this.pending)
    })
  }
}

/** outranks reports whether open menu a keeps a request for b waiting. */
function outranks(a: Surface, b: Surface): boolean {
  return a !== b && (a.mod !== b.mod || a.priority > b.priority)
}

/** keep is the one request kept when request a arrives while b waits. */
function keep(a: Surface, b: Surface): Surface {
  return a.mod === b.mod && b.priority > a.priority ? b : a
}
