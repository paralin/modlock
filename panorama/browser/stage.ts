// Stage draws the mods' interfaces on a page: one screen of 1920 by 1080 layout
// units, as the game lays a player's out, scaled to the space it has. The
// preview and the editor's Player View each hold one and turn its reports into
// messages of their own.

import type { Screen } from '../../src/wasm/ui/ui.pb.js'
import {
  createDrawing,
  type Drawing,
  type DrawingReport,
  type Layouts,
} from '../src/draw.js'
import { DomPanel, domPanorama } from './dom.js'

/** Stage is one player's screen on a page. */
export class Stage {
  private readonly drawing: Drawing

  /**
   * Stage draws in element, which the page lays out 1920 by 1080 pixels with
   * its transform's origin at the top left, below what element already holds.
   */
  constructor(
    private readonly element: HTMLElement,
    report: (report: DrawingReport) => void,
    layouts?: Layouts,
  ) {
    // The drawing fills the screen, as the game's interface layer does.
    const root = new DomPanel('Panel', 'ModlockUi')
    root.hittest = false
    root.applyStyle({ width: '100%', height: '100%' })
    element.prepend(root.element)
    this.drawing = createDrawing(domPanorama, root, report, layouts)
  }

  /** draw shows screen. */
  draw(screen: Screen): void {
    this.drawing.draw(screen)
  }

  /** fit scales the screen to width by height pixels, centered if asked. */
  fit(width: number, height: number, centered = false): void {
    const scale = Math.min(width / 1920, height / 1080)
    const left = centered ? (width - 1920 * scale) / 2 : 0
    const top = centered ? (height - 1080 * scale) / 2 : 0
    this.element.style.transform = `translate(${left}px, ${top}px) scale(${scale})`
  }
}
