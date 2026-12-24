// A list's rows are panels like any other, which the drawing makes. ListRows
// makes them a list: the wheel scrolls it, the keyboard steps a focus through
// it, and a press or the game's activate chooses a row.

import type { Lists } from '../list.js'
import { layoutSize } from '../measure.js'
import type { Drawn } from '../drawn.js'
import type { Panel, Panorama } from '../panel.js'

/** ListRows binds the player's input to the panels of the drawn lists. */
export class ListRows {
  /** pressed holds the row panels a press is bound to. */
  private readonly pressed = new WeakSet<Panel>()

  /**
   * redraw draws the last screen again; choose tells the mod the player chose
   * the row with a key.
   */
  constructor(
    private readonly panorama: Panorama,
    private readonly lists: Lists,
    private readonly redraw: () => void,
    private readonly choose: (mod: string, id: string, key: string) => void,
  ) {}

  /**
   * bind binds the wheel and the keyboard to each list's panel and a press to
   * each row's, once per panel, and reads the height each list shows. A list
   * whose height changed, or that is not laid out yet, is drawn again shortly;
   * one never laid out is waited on once.
   */
  bind(
    mod: string,
    lists: readonly string[],
    drawn: ReadonlyMap<string, Drawn>,
  ): void {
    let again = false
    for (const id of lists) {
      // Bind a panel the list was not drawn in before, then its rows'.
      const panel = drawn.get(id)?.panel
      if (!panel) continue
      const scroll = this.lists.scroll(mod, id)
      if (scroll.panel !== panel) {
        scroll.panel = panel
        this.bindWheel(mod, id, panel)
        this.bindKeys(mod, id, panel)
      }
      panel.hittest = true
      this.bindRows(mod, id, scroll.slots, drawn)

      // Read the height the list shows.
      const [, height] = layoutSize(panel)
      if (height > 0 && height !== scroll.viewport) {
        scroll.viewport = height
        again = true
      } else if (height <= 0 && !scroll.waited) {
        scroll.waited = true
        again = true
      }
    }
    if (again && this.panorama.Schedule) {
      this.panorama.Schedule(0, () => this.redraw())
    }
  }

  /** bindWheel scrolls a list by the wheel over its panel. */
  private bindWheel(mod: string, id: string, panel: Panel): void {
    const wheel = (steps: number) => {
      const moved = this.lists.step(mod, id, steps)
      if (moved) this.redraw()
      return moved
    }
    this.panorama.RegisterEventHandler?.('ScrollUp', panel, () => wheel(-1))
    this.panorama.RegisterEventHandler?.('ScrollDown', panel, () => wheel(1))
  }

  /**
   * bindKeys lets a list's panel take the keyboard focus, which the game's
   * move events step through the rows and its activate chooses the row
   * focused.
   */
  private bindKeys(mod: string, id: string, panel: Panel): void {
    // Step the focus a row at a time, and choose the row it rests on.
    const move = (delta: number) => {
      if (this.lists.move(mod, id, delta)) this.redraw()
    }
    panel.SetAcceptsFocus?.(true)
    panel.SetPanelEvent('onmoveup', () => move(-1))
    panel.SetPanelEvent('onmovedown', () => move(1))
    panel.SetPanelEvent('onactivate', () =>
      this.chooseRow(mod, id, this.lists.scroll(mod, id).focus.key),
    )
  }

  /**
   * bindRows binds a press to each drawn row's panel, once per panel: the
   * press focuses the row its panel shows then and chooses it.
   */
  private bindRows(
    mod: string,
    id: string,
    slots: ReadonlyMap<string, string>,
    drawn: ReadonlyMap<string, Drawn>,
  ): void {
    for (const slot of slots.keys()) {
      const panel = drawn.get(slot)?.panel
      if (!panel) continue
      panel.hittest = true
      if (this.pressed.has(panel)) continue
      this.pressed.add(panel)
      panel.SetPanelEvent('onactivate', () => {
        this.chooseRow(mod, id, this.lists.focusSlot(mod, id, slot))
        this.redraw()
      })
    }
  }

  /** chooseRow chooses the row with key, if any. */
  private chooseRow(mod: string, id: string, key: string): void {
    if (key !== '') this.choose(mod, id, key)
  }
}
