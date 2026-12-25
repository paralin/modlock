import { beforeEach, expect, test } from 'bun:test'

import type { Hosting } from '../../../cli/cli.pb.js'
import { installVscode } from './vscode.js'

const { Session } = await import('../session.js')
const { Sidebar } = await import('../sidebar.js')

beforeEach(installVscode)

test('a session shows its server, mods and players', () => {
  const session = new Session()
  const sidebar = new Sidebar(session)
  expect(sidebar.getChildren()).toEqual([])
  session.start()
  session.mods.set('arena', {
    name: 'arena',
    state: 'failed',
    error: 'no main',
  })
  session.players.set(4, { slot: 4, name: '' })
  session.players.set(1, { slot: 1, name: 'Ana' })
  const [server, mods, players] = sidebar.getChildren()
  expect(server).toMatchObject({
    label: 'Deadlock server',
    description: 'starting',
  })
  expect(sidebar.getChildren(mods)).toMatchObject([
    { label: 'arena', description: 'no main', icon: 'error' },
  ])

  // Players are in the order of their slots, and one with no name has its.
  expect(players?.description).toBe('2')
  expect(sidebar.getChildren(players)).toMatchObject([
    { label: 'Ana', slot: 1 },
    { label: 'Player 4', slot: 4 },
  ])

  // A row's command is given the row, which holds the player's slot.
  const [ana] = sidebar.getChildren(players)
  expect(sidebar.getTreeItem(ana!)).toMatchObject({
    collapsibleState: 'none',
    command: { command: 'modlock.showPlayerView', arguments: [ana] },
  })
  expect(sidebar.getTreeItem(players!)).toMatchObject({
    collapsibleState: 'expanded',
  })
})

test('the server row says when the mods run without the game', () => {
  const session = new Session()
  const sidebar = new Sidebar(session)
  session.start()
  session.sandbox = 'Deadlock is not installed'
  expect(sidebar.getChildren()[0]).toMatchObject({
    label: 'Sandbox',
    description: 'starting',
    icon: 'loading~spin',
  })
  session.ready = true
  expect(sidebar.getChildren()[0]).toMatchObject({
    description: 'without the game',
    icon: 'beaker',
  })
})

test('the invite row shows how friends join now', () => {
  const session = new Session()
  const sidebar = new Sidebar(session)
  session.start()
  const row = (lobby: Hosting['lobby']) => {
    session.hosting = { joinCode: 'abc', lobby }
    return sidebar.getChildren()[0]?.description
  }
  expect(row(undefined)).toBe('opening a lobby')
  expect(row({ case: 'lobbyUrl', value: 'steam://join' })).toBe('steam://join')
  expect(row({ case: 'reconnecting', value: true })).toBe(
    'reconnecting to the lobby',
  )
  expect(row({ case: 'unlisted', value: 'Steam is closed' })).toBe(
    'modlock join abc',
  )
})
