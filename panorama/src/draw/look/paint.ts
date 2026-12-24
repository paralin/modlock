// The painter writes what a node looks like onto its panel. Styles stack: the
// node's own, its hover's while the pointer is over it, an entry's focus ring
// while it holds the keyboard, the look its mod's timelines give it, and a
// phase over all of them. A property a style drops returns to its resting
// value, so a transition eases it.

import type { Drawn } from '../drawn.js'
import type { Panel, Panorama } from '../panel.js'
import { rest } from './css.js'
import { entryFocused } from './stock.js'

/** refused holds the kinds of call the game refused, each logged once. */
const refused = new Set<string>()

/** Painter paints drawn nodes and shows what each shows under the pointer. */
export class Painter {
  /**
   * current returns the node as last drawn while it still holds panel, so a
   * step scheduled for an earlier drawing changes nothing.
   */
  constructor(
    private readonly panorama: Panorama,
    private readonly current: (
      mod: string,
      id: string,
      panel: Panel,
    ) => Drawn | undefined,
  ) {}

  /**
   * attempt returns what fn returns, or undefined when the game refuses it,
   * logging each refused kind of call once, so one refused call leaves the
   * rest of the screen drawn.
   */
  attempt<T>(what: string, fn: () => T): T | undefined {
    try {
      return fn()
    } catch (error) {
      if (!refused.has(what)) {
        refused.add(what)
        this.panorama.Msg(
          `[Modlock] the game refused to ${what}: ${String(error)}`,
        )
      }
      return undefined
    }
  }

  /** write sets one style property; a refused property leaves the rest drawn. */
  write(panel: Panel, name: string, value: string): void {
    this.attempt(`set the style ${name}`, () => {
      panel.style[name] = value
    })
  }

  /**
   * paint writes the style the node's panel should hold now, returning each
   * property it no longer sets to its resting value.
   */
  paint(drawn: Drawn): void {
    const target = {
      ...drawn.style,
      ...(drawn.over ? drawn.hover : {}),
      ...(drawn.focused ? entryFocused : {}),
      ...drawn.timed,
      ...drawn.phase,
    }
    for (const name of Object.keys(drawn.written)) {
      if (!(name in target) && name in rest) {
        this.write(drawn.panel, name, rest[name]!)
      }
    }
    for (const [name, value] of Object.entries(target)) {
      if (drawn.written[name] !== value) {
        this.write(drawn.panel, name, value)
      }
    }
    drawn.written = target
  }

  /** retime paints the look the mod's timelines now give the node. */
  retime(
    drawn: Drawn,
    look: { style: Record<string, string>; classes: string[] },
  ): void {
    reclass(
      drawn.panel,
      [...drawn.classes, ...drawn.timedClasses],
      [...drawn.classes, ...look.classes],
    )
    drawn.timed = look.style
    drawn.timedClasses = look.classes
    this.paint(drawn)
  }

  /**
   * hover answers the pointer entering or leaving the node's panel: it plays
   * the hover sound, shows or hides the tooltip and draws or lifts the hover
   * style.
   */
  hover(drawn: Drawn, over: boolean): void {
    drawn.over = over
    if (over && drawn.hoverSound) {
      this.panorama.PlaySound?.(drawn.hoverSound)
    }
    if (over) this.tip(drawn)
    else this.untip(drawn)
    this.paint(drawn)
  }

  /** focus draws or lifts an entry's focus ring as it takes or loses the keyboard. */
  focus(drawn: Drawn, focused: boolean): void {
    if (drawn.focused === focused) return
    drawn.focused = focused
    this.paint(drawn)
  }

  /**
   * retip shows at once what a draw changed under the pointer, where before
   * is the node as drawn before.
   */
  retip(drawn: Drawn, before: Drawn | undefined): void {
    const changed =
      (drawn.tipped === 'text' && !drawn.tooltip) ||
      (drawn.tipped === 'item' && drawn.item !== before?.item) ||
      (drawn.tipped === 'ability' &&
        (drawn.ability !== before?.ability ||
          drawn.abilityPlayer !== before.abilityPlayer))
    if (!changed) return
    this.untip(drawn)
    if (drawn.over) this.tip(drawn)
  }

  /** untip hides the tooltip, shop card or ability window a node's panel shows. */
  untip(drawn: Drawn): void {
    const tip = drawn.tipped
    drawn.tipped = ''
    if (tip === 'ability') {
      this.panorama.DispatchEvent(
        'CitadelHideAbilityDetailsTooltip',
        drawn.panel,
      )
    } else if (tip === 'item') {
      this.panorama.DispatchEvent('CitadelHideModHoverTooltip', drawn.panel)
    } else if (tip === 'text') {
      this.panorama.DispatchEvent('UIHideTextTooltip', drawn.panel)
    }
  }

  /**
   * tip shows what a node's panel shows under the pointer: its ability's
   * window, else its item's shop card, else its tooltip. The card's second
   * value is the game's default, as its own shop hover sends.
   */
  private tip(drawn: Drawn): void {
    if (drawn.ability) {
      this.panorama.DispatchEvent(
        'CitadelShowAbilityDetailsTooltip',
        drawn.panel,
        drawn.ability,
        drawn.abilityPlayer,
      )
      drawn.tipped = 'ability'
    } else if (drawn.item) {
      this.panorama.DispatchEvent(
        'CitadelShowModHoverTooltip',
        drawn.panel,
        drawn.item,
        0,
      )
      drawn.tipped = 'item'
    } else if (drawn.tooltip) {
      this.panorama.DispatchEvent(
        'UIShowTextTooltip',
        drawn.panel,
        drawn.tooltip,
      )
      drawn.tipped = 'text'
    }
  }

  /**
   * animate starts what a draw set moving: a new panel eases from its enter
   * style on the next frame, and a new cycle starts swinging. kept is the
   * node as drawn before when it keeps its panel.
   */
  animate(
    mod: string,
    id: string,
    drawn: Drawn,
    entering: boolean,
    kept: Drawn | undefined,
  ): void {
    const { panel, cycle } = drawn
    if (entering) {
      this.panorama.Schedule?.(0, () => this.settle(mod, id, panel))
    }
    if (cycle && kept?.cycle?.key !== cycle.key) {
      this.panorama.Schedule?.(0, () =>
        this.swing(mod, id, panel, cycle.key, 0),
      )
    }
  }

  /** settle lifts a new panel's enter style, so it eases to the node's. */
  private settle(mod: string, id: string, panel: Panel): void {
    const drawn = this.current(mod, id, panel)
    if (drawn && !drawn.cycle) {
      drawn.phase = {}
      this.paint(drawn)
    }
  }

  /**
   * swing moves a cycling node to the far end of its cycle on even steps and
   * back on odd ones, until it has swung count times or its panel or cycle
   * changes.
   */
  private swing(
    mod: string,
    id: string,
    panel: Panel,
    key: string,
    step: number,
  ): void {
    // Stop once the node holds another panel or cycle.
    const drawn = this.current(mod, id, panel)
    const cycle = drawn?.cycle
    if (!drawn || cycle?.key !== key) {
      return
    }

    // Swing, and come back for the next step.
    const done = cycle.count !== 0 && step >= cycle.count * 2
    drawn.phase = done || step % 2 === 1 ? {} : cycle.style
    this.paint(drawn)
    if (!done) {
      this.panorama.Schedule?.(cycle.seconds, () =>
        this.swing(mod, id, panel, key, step + 1),
      )
    }
  }
}

/** classNames keeps the names a panel's class can have: letters, digits, '_' and '-'. */
export function classNames(names: Iterable<string>): string[] {
  return [...names].filter((name) => /^[\w-]+$/.test(name))
}

/**
 * reclass moves panel from the classes had to those in want, one by one so a
 * sheet's transitions run.
 */
export function reclass(
  panel: Panel,
  had: readonly string[],
  want: readonly string[],
): void {
  for (const name of new Set(had)) {
    if (!want.includes(name)) {
      panel.RemoveClass(name)
    }
  }
  for (const name of new Set(want)) {
    if (!had.includes(name)) {
      panel.AddClass(name)
    }
  }
}
