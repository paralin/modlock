import { expect, test } from 'bun:test'

import type { DomPanel } from './dom.js'
import { installTestDocument } from './test-document.js'

// DomPanel builds on the page's document, which this test stands in for.
installTestDocument()

const { DomPanel: Panel, domPanorama } = await import('./dom.js')

/** Handler is a panel's oncontextmenu. */
type Handler = (...args: unknown[]) => boolean | void

// tree builds a card holding a label, under a root, on the page, and logs
// each oncontextmenu the panels run and the arguments they receive.
function tree() {
  const root = new Panel('Panel', 'root')
  const card = new Panel('Panel', 'card')
  const label = new Panel('Label', 'label')
  card.SetParent(root)
  label.SetParent(card)
  document.body.append(root.element)
  const log: string[] = []
  const args: unknown[][] = []
  const on = (panel: DomPanel, handler?: Handler) =>
    panel.SetPanelEvent('oncontextmenu', (...received) => {
      log.push(panel.id)
      args.push(received)
      return handler?.(...received)
    })
  const rightClick = (panel: DomPanel | Element) => {
    const element = panel instanceof Panel ? panel.element : panel
    const event = new MouseEvent('contextmenu', {
      bubbles: true,
      cancelable: true,
    })
    element.dispatchEvent(event)
    return event
  }
  return { root, card, label, log, args, on, rightClick }
}

test('a right click runs the innermost oncontextmenu', () => {
  const { root, card, label, log, args, on, rightClick } = tree()
  on(root)
  // A handler may refuse the click and still count as the one that ran.
  on(card, () => false)

  // The label has no handler, so the card's runs and the root's does not.
  // It is called with no arguments, as onactivate is, and the browser menu
  // stays hidden.
  let event = rightClick(label)
  expect(event.defaultPrevented).toBe(true)
  expect(log.splice(0)).toEqual(['card'])
  expect(args.splice(0)).toEqual([[]])

  // The panel under the pointer wins when a script registers its own
  // handler, the same slot a layout attribute uses.
  domPanorama.RegisterEventHandler('oncontextmenu', label, (...received) => {
    log.push(label.id)
    args.push(received)
  })
  event = rightClick(label)
  expect(event.defaultPrevented).toBe(true)
  expect(log.splice(0)).toEqual(['label'])
  expect(args.splice(0)).toEqual([[]])

  // A disabled panel is skipped, so the panel above it hears the click.
  label.enabled = false
  card.enabled = false
  event = rightClick(label)
  expect(event.defaultPrevented).toBe(true)
  expect(log.splice(0)).toEqual(['root'])
  expect(args.splice(0)).toEqual([[]])

  // With no enabled handler, nothing runs and the browser menu is left alone.
  root.enabled = false
  event = rightClick(label)
  expect(event.defaultPrevented).toBe(false)
  expect(log).toEqual([])
  expect(args).toEqual([])
})

test('a number entry text field keeps the browser menu', () => {
  const { root, log, on, rightClick } = tree()
  const entry = domPanorama.CreatePanel('NumberEntry', root, 'count')
  on(entry)
  const field = entry.element.querySelector('input.p-NumberEntryField')
  const step = entry.element.querySelector('button.p-NumberEntryStep')

  // The text portion does not run the entry's oncontextmenu, and the
  // browser's own menu is left to show.
  const onField = rightClick(field!)
  expect(onField.defaultPrevented).toBe(false)
  expect(log.splice(0)).toEqual([])

  // The + and - buttons are the entry, so its handler runs.
  const onStep = rightClick(step!)
  expect(onStep.defaultPrevented).toBe(true)
  expect(log).toEqual(['count'])
})
