// The preview shows Panorama's tooltips as the game does: a panel event, such
// as UIShowTextTooltip, names the panel the tooltip belongs to and what it
// shows, and the tooltip appears beside that panel until the matching hide
// event, or until the panel leaves the page.

import type { DomPanel } from '../dom.js'
import { top } from '../panel/drag.js'

/**
 * tooltipEvents are the panel events that show and hide tooltips, with the
 * values each takes after the panel, as layouts and scripts dispatch them.
 */
export const tooltipEvents = new Set([
  // text, then a style class for the styled one.
  'UIShowTextTooltip',
  'UIShowTextTooltipStyled',
  'UIHideTextTooltip',
  // title and text.
  'UIShowTitleTextTooltip',
  'UIHideTitleTextTooltip',
  // tooltip id and layout path, then parameters as a=1&b=2.
  'UIShowCustomLayoutTooltip',
  'UIShowCustomLayoutParametersTooltip',
  // tooltip id.
  'UIHideCustomLayoutTooltip',
])

/** Shown is a tooltip on the page and the panel it belongs to. */
interface Shown {
  readonly container: DomPanel
  readonly contents: DomPanel
  owner: DomPanel
  /** layout is the layout a custom tooltip's contents loaded, if any. */
  layout?: string
}

/**
 * Tooltips holds the page's tooltips, each built as the game's tooltip_base
 * layout builds one: a TooltipContainer holding arrows around the Contents
 * panel, which the text, title text or custom layout fills. A shown tooltip
 * has the TooltipVisible class and the class of the arrow toward its panel,
 * and follows that panel each frame. One text tooltip and one title text
 * tooltip serve the whole page, and each custom tooltip id has its own, so
 * showing one again moves it to the new panel.
 */
export class Tooltips {
  private readonly shown = new Map<string, Shown>()
  private frame = 0

  /**
   * make returns a new panel of type with id; localize returns what the page
   * shows for a text, a #token included, on a panel.
   */
  constructor(
    private readonly make: (type: string, id: string) => DomPanel,
    private readonly localize: (text: string, panel: DomPanel) => string,
  ) {}

  /** dispatch handles one tooltip event on owner. */
  dispatch(event: string, owner: DomPanel, values: readonly unknown[]): void {
    // Each value is text, or a number shown as text.
    const name = (index: number) => {
      const value = values[index]
      return typeof value === 'string' || typeof value === 'number'
        ? String(value)
        : ''
    }
    const text = (index: number) => this.localize(name(index), owner)
    switch (event) {
      case 'UIShowTextTooltip':
      case 'UIShowTextTooltipStyled': {
        const shown = this.show('text', owner, 'TextContents')
        const style = event === 'UIShowTextTooltipStyled' ? name(1) : ''
        shown.container.SwitchClass('tooltipstyle', style)
        this.label(shown.contents, 'TextLabel').text = text(0)
        return
      }
      case 'UIShowTitleTextTooltip': {
        const shown = this.show('title', owner, 'TitleTextContents')
        this.label(shown.contents, 'TitleLabel').text = text(0)
        this.label(shown.contents, 'TextLabel').text = text(1)
        return
      }
      case 'UIShowCustomLayoutTooltip':
      case 'UIShowCustomLayoutParametersTooltip':
        this.custom(owner, name(0), name(1), name(2))
        return
      case 'UIHideTextTooltip':
        this.hide('text')
        return
      case 'UIHideTitleTextTooltip':
        this.hide('title')
        return
      case 'UIHideCustomLayoutTooltip':
        this.hide(`custom:${name(0)}`)
        return
    }
  }

  // custom shows the tooltip with id, loading layout into its contents with
  // the parameters as attributes its scripts read, once per layout.
  private custom(owner: DomPanel, id: string, layout: string, query: string) {
    // Give the contents the parameters before its scripts run.
    const shown = this.show(`custom:${id}`, owner, '')
    for (const [name, value] of new URLSearchParams(query)) {
      shown.contents.SetAttributeString(name, value)
    }

    // Load the layout the first time, or when the id shows another one.
    if (shown.layout === layout) return
    shown.layout = layout
    shown.contents.RemoveAndDeleteChildren()
    shown.contents.BLoadLayout(layout)
  }

  // show returns the tooltip key names, built on first use, moved to owner
  // and made visible.
  private show(key: string, owner: DomPanel, contentsClass: string): Shown {
    // Build the tooltip the first time, in the page's top panel.
    let shown = this.shown.get(key)
    if (!shown || !shown.container.IsValid()) {
      shown = this.build(owner, contentsClass)
      this.shown.set(key, shown)
    }
    shown.owner = owner
    top(owner).element.append(shown.container.element)

    // Show it beside its panel from this frame on.
    shown.container.AddClass('TooltipVisible')
    shown.container.applyStyle({ opacity: '1' })
    this.place(shown)
    this.follow()
    return shown
  }

  // hide hides the tooltip key names, keeping it for the next show.
  private hide(key: string): void {
    const shown = this.shown.get(key)
    if (shown) conceal(shown)
  }

  // build makes a tooltip's panels as tooltip_base lays them out, with the
  // look the game's tooltip sheets give them.
  private build(owner: DomPanel, contentsClass: string): Shown {
    // The container takes no pointer and fades in and out.
    const container = this.make('TooltipBase', '')
    container.AddClass('TooltipContainer')
    container.hittest = false
    container.hittestchildren = false
    container.applyStyle({
      flowChildren: 'down',
      zIndex: '1000',
      opacity: '0',
      transitionProperty: 'opacity',
      transitionDuration: '0.175s',
    })

    // Its arrows surround a row of the side arrows and the contents.
    for (const id of ['TopArrow', 'Row', 'BottomArrow']) {
      const part = this.make('Panel', id === 'Row' ? '' : id)
      part.SetParent(container)
      if (id !== 'Row') continue
      part.AddClass('TooltipRow')
      part.applyStyle({ flowChildren: 'right' })
    }
    const row = container.GetChild(1)!
    this.make('Panel', 'LeftArrow').SetParent(row)
    const contents = this.make('TooltipContents', 'Contents')
    contents.SetParent(row)
    this.make('Panel', 'RightArrow').SetParent(row)

    // The contents draw as the game's dark rounded box.
    contents.applyStyle({
      flowChildren: 'down',
      backgroundColor: '#181716',
      border: '1px solid rgba(255, 255, 255, 0.025)',
      borderRadius: '8px',
      padding: '8px 16px 10px 16px',
    })
    if (contentsClass) {
      contents.AddClass(contentsClass)
      contents.applyStyle({ maxWidth: '350px', minWidth: '80px' })
    }
    return { container, contents, owner }
  }

  // label returns the contents' label with id, made the first time with the
  // look the game's text and title text tooltips give it.
  private label(contents: DomPanel, id: string): DomPanel {
    // Reuse the label once made.
    const found = contents.FindChild(id)
    if (found) return found

    // Make it in the game's text or title style.
    const label = this.make('Label', id)
    label.SetParent(contents)
    const title = id === 'TitleLabel'
    Object.assign(label.style, {
      fontSize: title ? '20px' : '18px',
      fontWeight: title ? 'bold' : 'normal',
      color: title ? '#ffffff' : '#ffefd7',
    })
    return label
  }

  // follow places each visible tooltip beside its panel every frame, and
  // hides one whose panel left the page, until none is visible.
  private follow(): void {
    if (this.frame) return
    const tick = () => {
      this.frame = 0
      let visible = false
      for (const shown of this.shown.values()) {
        if (!shown.container.BHasClass('TooltipVisible')) continue
        if (!shown.owner.IsValid() || !shown.owner.element.isConnected) {
          conceal(shown)
          continue
        }
        this.place(shown)
        visible = true
      }
      if (visible) this.frame = requestAnimationFrame(tick)
    }
    this.frame = requestAnimationFrame(tick)
  }

  // place puts a tooltip to the right of its panel, or to its left where
  // the right has no room, centered on it and kept on the screen, with the
  // arrow toward the panel.
  private place(shown: Shown): void {
    // Measure the panel and the tooltip in the top panel's units.
    const screen = top(shown.owner).element
    const bounds = screen.getBoundingClientRect()
    const scale = bounds.width / (screen.offsetWidth || 1)
    const owner = shown.owner.element.getBoundingClientRect()
    const left = (owner.left - bounds.left) / scale
    const right = (owner.right - bounds.left) / scale
    const middle = (owner.top + owner.height / 2 - bounds.top) / scale
    const { offsetWidth: width, offsetHeight: height } = shown.container.element

    // Prefer the right, and keep the tooltip on the screen.
    const fits = right + width <= screen.offsetWidth
    const x = fits ? right : Math.max(0, left - width)
    const y = Math.min(
      Math.max(0, middle - height / 2),
      screen.offsetHeight - height,
    )
    shown.container.SetHasClass('LeftArrowVisible', fits)
    shown.container.SetHasClass('RightArrowVisible', !fits)
    shown.container.applyStyle({
      x: `${Math.round(x)}px`,
      y: `${Math.round(Math.max(0, y))}px`,
    })
  }
}

// conceal fades a tooltip out, as the game's TooltipVisible class does.
function conceal(shown: Shown): void {
  shown.container.RemoveClass('TooltipVisible')
  shown.container.applyStyle({ opacity: '0' })
}
