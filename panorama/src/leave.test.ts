// Contract tests for the renderer's Leave button: it stands in for the stock
// one while held, asks the server to release the player, falls back to the
// stock disconnect, and gives the stock button back on release.
import { expect, test } from 'bun:test'

import {
  LEAVE_COMMAND,
  LEAVE_FALLBACK_SECONDS,
  LEAVE_ID,
  LeaveButton,
  type LeavePanel,
  STOCK_LEAVE_ID,
} from './leave.js'

/** FakePanel is a panel tree node with the calls the button makes. */
class FakePanel implements LeavePanel {
  readonly style: Record<string, string | null> = {}
  readonly children: FakePanel[] = []
  readonly events = new Map<string, () => void>()
  parent: FakePanel | null = null
  valid = true

  constructor(readonly id: string) {}

  add(child: FakePanel): FakePanel {
    child.parent = this
    this.children.push(child)
    return child
  }

  IsValid(): boolean {
    return this.valid
  }
  GetParent(): FakePanel | null {
    return this.parent
  }
  FindChild(id: string): FakePanel | null {
    return this.children.find((c) => c.valid && c.id === id) ?? null
  }
  FindChildTraverse(id: string): FakePanel | null {
    for (const child of this.children) {
      if (!child.valid) continue
      if (child.id === id) return child
      const found = child.FindChildTraverse(id)
      if (found) return found
    }
    return null
  }
  MoveChildBefore(child: LeavePanel, before: LeavePanel): void {
    const list = this.children
    list.splice(list.indexOf(child as FakePanel), 1)
    list.splice(list.indexOf(before as FakePanel), 0, child as FakePanel)
  }
  SetPanelEvent(event: string, handler: () => void): void {
    this.events.set(event, handler)
  }
  DeleteAsync(): void {
    this.valid = false
  }
}

function setup() {
  // Build an escape menu that holds the stock Leave.
  const hud = new FakePanel('Hud')
  const menu = hud.add(new FakePanel('EscapeMenu'))
  const stock = menu.add(new FakePanel(STOCK_LEAVE_ID))

  // Record what the button asks of the game.
  const commands: string[] = []
  const scheduled: [number, () => void][] = []
  let disconnects = 0
  const button = new LeaveButton(hud, {
    create: (_type, parent, id) => (parent as FakePanel).add(new FakePanel(id)),
    command: (line) => commands.push(line),
    disconnect: () => {
      disconnects++
    },
    Schedule: (seconds, callback) => scheduled.push([seconds, callback]),
  })
  return {
    hud,
    menu,
    stock,
    button,
    commands,
    scheduled,
    disconnects: () => disconnects,
  }
}

test('hold stands in for the stock Leave once, before it', () => {
  // Holding twice builds one button.
  const { menu, stock, button } = setup()
  button.hold()
  button.hold()
  expect(menu.children.map((c) => c.id)).toEqual([LEAVE_ID, STOCK_LEAVE_ID])
  expect(stock.style.visibility).toBe('collapse')
})

test('a press asks the server, then falls back to the stock disconnect', () => {
  // Hold the menu and press our Leave twice.
  const { menu, button, commands, scheduled, disconnects } = setup()
  button.hold()
  const own = menu.FindChild(LEAVE_ID)!
  own.events.get('onactivate')!()
  own.events.get('onactivate')!()

  // Only the first press asks the server, and it schedules the fallback.
  expect(commands).toEqual([LEAVE_COMMAND])
  expect(scheduled).toHaveLength(1)
  expect(scheduled[0]![0]).toBe(LEAVE_FALLBACK_SECONDS)
  expect(disconnects()).toBe(0)

  // The server never answers, so the stock disconnect runs.
  scheduled[0]![1]()
  expect(disconnects()).toBe(1)
})

test('release gives the stock Leave back, even after a new script', () => {
  // Hold the stock Leave.
  const { hud, menu, stock, button } = setup()
  button.hold()

  // A later script releases what this one held.
  new LeaveButton(hud, {
    create: () => {
      throw new Error('release creates nothing')
    },
    command: () => {},
    disconnect: () => {},
    Schedule: () => {},
  }).release()

  // Our button is gone and the sheets show the stock one again.
  expect(menu.FindChild(LEAVE_ID)).toBeNull()
  expect(stock.style.visibility).toBeNull()

  // Holding again after release builds a fresh button.
  button.hold()
  expect(menu.FindChild(LEAVE_ID)).not.toBeNull()
})

test('hold waits for the escape menu', () => {
  // A HUD without an escape menu gets no button.
  const hud = new FakePanel('Hud')
  const button = new LeaveButton(hud, {
    create: () => {
      throw new Error('no menu yet')
    },
    command: () => {},
    disconnect: () => {},
    Schedule: () => {},
  })
  button.hold()
  button.release()
  expect(hud.children).toHaveLength(0)
})
