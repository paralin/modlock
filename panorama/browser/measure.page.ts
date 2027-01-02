// The page measure.test.ts opens in a browser. It lays out the panels the test
// describes and reports their boxes.

import { DomPanel } from './dom.js'
import { control } from './panel/controls.js'
import { PanelStyle } from './style/panel-style.js'

/** Described is a panel to lay out, with its styles as Panorama writes them. */
export interface Described {
  readonly type: string
  readonly id: string
  readonly styles: Readonly<Record<string, string>>
  /** text is a label's markup. */
  readonly text?: string
  /** pictures is the styles of the pictures in a label's markup. */
  readonly pictures?: Readonly<Record<string, string>>
  readonly children?: readonly Described[]
}

/** build makes the panel described, with its children in it. */
function build(described: Described): DomPanel {
  // Style the panel once its children are in it.
  const { type, id, styles, text, pictures, children = [] } = described
  const panel = new DomPanel(type, id, control(type, {}))
  for (const child of children) build(child).SetParent(panel)
  panel.applyStyle(styles)

  // Name the parts of a number entry as the game's own layout does.
  const parts = panel.element.querySelectorAll(
    '.p-NumberEntryField, .p-NumberEntryStep',
  )
  const names = ['TextEntry', 'IncrementButton', 'DecrementButton']
  if (type === 'NumberEntry')
    parts.forEach((part, i) => part.setAttribute('data-id', names[i]!))

  // Style a label's pictures as a sheet would by their class.
  if (text !== undefined) {
    panel.html = true
    panel.text = text
    for (const picture of panel.element.querySelectorAll('.p-InlineImage')) {
      picture.setAttribute('data-id', 'picture')
      Object.assign(PanelStyle.of(picture)?.written ?? {}, pictures)
    }
  }
  return panel
}

/**
 * report returns the box of each panel under root by its id, as its left, top,
 * width and height, how it cuts what reaches past it and is masked, whether it
 * draws apart from what is behind it, whether it is drawn at all, and which panel
 * shows at its center.
 */
function report(root: HTMLElement): Record<string, string> {
  // Bring the page into the window, where a point can be found, then measure.
  const found: Record<string, string> = {}
  root.scrollIntoView()
  const from = root.getBoundingClientRect()
  for (const each of root.querySelectorAll<HTMLElement>('[data-id]')) {
    // Measure the panel, and find what shows at its center.
    const { left, top, width, height } = each.getBoundingClientRect()
    const id = each.dataset.id ?? ''
    const shown = document.elementFromPoint(left + width / 2, top + height / 2)
    found[`${id} top`] =
      shown?.closest<HTMLElement>('[data-id]')?.dataset.id ?? ''
    found[id] = [left - from.left, top - from.top, width, height]
      .map(Math.round)
      .join(' ')

    // Then read how it is cut, masked and layered.
    const { overflowX, maskImage, isolation, willChange, visibility } =
      getComputedStyle(each)
    found[`${id} cut`] = overflowX
    found[`${id} mask`] = maskImage
    found[`${id} drawn`] = visibility
    found[`${id} layer`] = `${isolation} ${willChange}`
  }
  return found
}

/** main lays out every page the test gave and sends the reports. */
async function main(): Promise<void> {
  // Give each page a room of its own.
  const { input: pages } = globalThis as unknown as {
    input: Record<string, Described>
  }
  const rooms = Object.entries(pages).map(([name, described]) => {
    // A page's percentages measure the room.
    const room = document.createElement('div')
    room.style.cssText = 'position: relative; width: 600px; height: 200px'
    room.append(build(described).element)
    document.body.append(room)
    return [name, room] as const
  })

  // Let the pictures load, then report.
  await new Promise((resolve) => setTimeout(resolve, 500))
  const reports = rooms.map(([name, room]) => [name, report(room)])
  await fetch('/report', {
    method: 'POST',
    body: JSON.stringify(Object.fromEntries(reports)),
  })
}

void main()
