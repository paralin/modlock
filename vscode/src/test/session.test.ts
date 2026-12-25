import { beforeEach, expect, test } from 'bun:test'

import type { HostEvent } from '../../../src/host_app/control/control.pb.js'
import { MessageKind } from '../../../src/host_app/control/control.pb.js'
import type { Change } from '../../../src/wasm/ui/ui.pb.js'
import { installVscode } from './vscode.js'

const { Session } = await import('../session.js')

beforeEach(installVscode)

/** running starts a session and logs what its views hear. */
function running() {
  const session = new Session()
  session.start()
  const seen: number[] = []
  let changes = 0
  session.onDidChange(() => changes++)
  session.onDidChangeSeen((slot) => seen.push(slot))
  const host = (body: HostEvent['body']) =>
    session.event({ body: { case: 'host', value: { body } } })
  const ui = (slot: number, mod: string, change: Change) =>
    host({ case: 'ui', value: { slot, mod, change } })
  const drained = () => [changes, ...seen.splice(0)]
  return { session, host, ui, drained }
}

test("a player's screen follows each mod's changes", () => {
  const { session, ui, drained } = running()
  ui(3, 'arena', { set: [{ id: 'a' }, { id: 'b' }] })
  ui(3, 'shop', { set: [{ id: 'c' }] })
  ui(3, 'arena', { set: [{ id: 'b', text: 'new' }], removed: ['a'] })
  expect(session.screen(3)).toEqual({
    trees: [
      { mod: 'arena', nodes: [{ id: 'b', text: 'new' }] },
      { mod: 'shop', nodes: [{ id: 'c' }] },
    ],
  })

  // A change to a screen is news to that player's view, not to the sidebar.
  expect(drained()).toEqual([0, 3, 3, 3])

  // A reset starts a mod's tree over, and one with no nodes left goes.
  ui(3, 'arena', { reset: true, set: [{ id: 'd' }] })
  ui(3, 'shop', { removed: ['c'] })
  expect(session.screen(3).trees).toEqual([
    { mod: 'arena', nodes: [{ id: 'd' }] },
  ])
  expect(session.screen(4)).toEqual({ trees: [] })
})

test('a player who leaves takes their screen and lines with them', () => {
  const { session, host, ui, drained } = running()
  host({ case: 'joined', value: { slot: 3, name: 'Ana' } })
  ui(3, 'arena', { set: [{ id: 'a' }] })
  session.said(3, '/hello')
  drained()
  host({ case: 'left', value: { slot: 3 } })
  expect(drained()).toEqual([2, 3])
  expect(session.players.size).toBe(0)
  expect(session.screen(3)).toEqual({ trees: [] })
  expect(session.transcript(3)).toEqual([])
})

test('a transcript keeps the latest lines, each with its own number', () => {
  const { session, host } = running()
  host({
    case: 'message',
    value: {
      slot: 1,
      mod: 'arena',
      kind: MessageKind.ANNOUNCEMENT,
      title: 'Round 1',
      text: 'Fight',
    },
  })
  host({ case: 'message', value: { slot: 2, mod: 'arena', text: 'Hi' } })
  session.said(1, '/vote')
  expect(session.transcript(1)).toEqual([
    {
      id: 1,
      mod: 'arena',
      kind: 'announcement',
      title: 'Round 1',
      text: 'Fight',
    },
    { id: 3, mod: '', kind: 'command', title: '', text: '/vote' },
  ])
  expect(session.transcript(2)[0]?.kind).toBe('chat')

  for (let line = 0; line < 200; line++) session.said(1, `/${line}`)
  const kept = session.transcript(1)
  expect([kept.length, kept[0]?.text, kept.at(-1)?.id]).toEqual([
    200,
    '/0',
    203,
  ])
})

test("the server's events set the map and each mod's state", () => {
  const { session, host, drained } = running()
  host({ case: 'ready', value: { map: 'street' } })
  host({ case: 'started', value: { mod: 'arena' } })
  host({ case: 'started', value: { mod: 'shop', reloaded: true } })
  host({ case: 'failed', value: { mod: 'arena', error: 'no main' } })
  expect([session.ready, session.map]).toEqual([true, 'street'])
  expect([...session.mods.values()]).toEqual([
    { name: 'arena', state: 'failed', error: 'no main' },
    { name: 'shop', state: 'reloaded' },
  ])

  // The server's own failure names no mod, and a log changes nothing.
  host({ case: 'failed', value: { error: 'crashed' } })
  host({ case: 'log', value: { mod: 'arena', text: 'hi' } })
  expect(session.mods.size).toBe(2)
  expect(drained()).toEqual([5])
})

test('a session that stops leaves nothing for the next', () => {
  const { session, ui, drained } = running()
  session.event({ body: { case: 'sandbox', value: { reason: 'no game' } } })
  session.event({ body: { case: 'hosting', value: { joinCode: 'abc' } } })
  ui(1, 'arena', { set: [{ id: 'a' }] })
  session.said(2, '/hello')
  drained()
  session.clear()

  // Each player who saw something is redrawn, now empty.
  expect(drained()).toEqual([3, 1, 2])
  expect(session).toMatchObject({ running: false, sandbox: '', map: '' })
  expect(session.hosting).toBeUndefined()
  expect(session.screen(1)).toEqual({ trees: [] })
})
