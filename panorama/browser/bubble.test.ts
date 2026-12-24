import { expect, test } from 'bun:test'

import { bubble, type BubbleHost } from './bubble.js'

/** Node is a test panel: its parent, flag and handler. */
interface Node {
  readonly id: string
  readonly parent: Node | null
  enabled: boolean
  handler?: (...args: unknown[]) => boolean | void
}

// tree builds a label inside a card inside a root, and a host that reads
// them.
function tree() {
  // Nest a label in a card in a root, all enabled.
  const root: Node = { id: 'root', parent: null, enabled: true }
  const card: Node = { id: 'card', parent: root, enabled: true }
  const label: Node = { id: 'label', parent: card, enabled: true }
  const host: BubbleHost<Node> = {
    parent: (panel) => panel.parent,
    enabled: (panel) => panel.enabled,
    handler: (panel) => panel.handler,
  }
  return { root, card, label, host }
}

test('the innermost enabled handler runs, with no arguments', () => {
  // Record which panel each handler runs on, and what it receives.
  const { root, card, label, host } = tree()
  const log: string[] = []
  const args: unknown[][] = []
  const on = (panel: Node, result?: boolean) => {
    panel.handler = (...received) => {
      log.push(panel.id)
      args.push(received)
      return result
    }
  }

  // Give the root and the card a handler, but not the label.
  on(root)

  // A handler that returns false still counts as the one that ran.
  on(card, false)

  // The label has no handler, so the card's runs and the root's does not.
  // claim runs first, once.
  const steps: string[] = []
  const claim = () => {
    steps.push('claim')
  }
  expect(bubble(label, host, claim)).toBe(true)
  expect(log.splice(0)).toEqual(['card'])
  expect(args.splice(0)).toEqual([[]])
  expect(steps).toEqual(['claim'])

  // A disabled panel is skipped, so the panel above it hears the event.
  card.enabled = false
  expect(bubble(label, host)).toBe(true)
  expect(log.splice(0)).toEqual(['root'])

  // With no enabled handler, nothing runs and claim is not called.
  root.enabled = false
  expect(bubble(label, host, claim)).toBe(false)
  expect(log).toEqual([])
  expect(steps).toEqual(['claim'])
  expect(bubble(null, host)).toBe(false)
})
