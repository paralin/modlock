// The page measure.test.ts opens in a browser. It lays out the panels the test
// describes and replaces itself with a report of their boxes.

import { DomPanel } from './dom.js'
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
  const panel = new DomPanel(type, id)
  for (const child of children) build(child).SetParent(panel)
  panel.applyStyle(styles)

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
 * width and height, and how it cuts what reaches past it and is masked.
 */
function report(root: HTMLElement): Record<string, string> {
  const found: Record<string, string> = {}
  const from = root.getBoundingClientRect()
  for (const each of root.querySelectorAll<HTMLElement>('[data-id]')) {
    const { left, top, width, height } = each.getBoundingClientRect()
    const id = each.dataset.id ?? ''
    found[id] = [left - from.left, top - from.top, width, height]
      .map(Math.round)
      .join(' ')
    const { overflowX, maskImage } = getComputedStyle(each)
    found[`${id} cut`] = overflowX
    found[`${id} mask`] = maskImage
  }
  return found
}

/** main lays out every page the test gave and prints the reports. */
async function main(): Promise<void> {
  // Give each page a room of its own.
  const { pages } = globalThis as unknown as {
    pages: Record<string, Described>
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
  const out = document.createElement('pre')
  out.textContent = JSON.stringify(Object.fromEntries(reports))
  document.body.replaceChildren(out)
}

void main()
