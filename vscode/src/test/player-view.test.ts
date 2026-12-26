import { beforeEach, expect, mock, test } from 'bun:test'
import type { Uri } from 'vscode'

import { installVscode, shown } from './vscode.js'

const { PlayerView } = await import('../player-view/view.js')
const { Session } = await import('../session.js')

beforeEach(installVscode)

/** opened shows the view of a session, and logs what its player does. */
function opened() {
  const session = new Session()
  const player = {
    command: mock(),
    press: mock(),
    change: mock(),
    window: mock(),
  }
  const at = { fsPath: '/extension' } as Uri
  const view = new PlayerView(at, session, player)
  view.show()
  const panel = shown.panels[0]!
  const posted = () => panel.webview.posted.splice(0)
  return { session, player, view, panel, posted }
}

/** join adds a player to the server. */
const join = (session: InstanceType<typeof Session>, slot: number, name = '') =>
  session.event({
    body: {
      case: 'host',
      value: { body: { case: 'joined', value: { slot, name } } },
    },
  })

test('the view follows the chosen player, or else the first', () => {
  const { session, view, panel, posted } = opened()
  session.start()
  expect(posted()).toMatchObject([{}, { running: true, player: '', lines: [] }])
  join(session, 5, 'Bo')
  join(session, 2)
  expect(posted()).toMatchObject([{ player: 'Bo' }, { player: 'Player 2' }])
  expect(panel.title).toBe('Player View: Player 2')

  // Only what the shown player sees redraws the page.
  session.said(5, '/hello')
  expect(posted()).toEqual([])
  view.show(5)
  expect(posted()).toMatchObject([
    { player: 'Bo', lines: [{ text: '/hello' }] },
  ])
  expect([shown.panels.length, panel.reveals]).toEqual([1, 1])
  session.event({
    body: {
      case: 'host',
      value: { body: { case: 'left', value: { slot: 5 } } },
    },
  })
  expect(panel.title).toBe('Player View: Player 2')
})

test('the page acts as the player it shows', () => {
  const { session, player, panel } = opened()
  const press = { type: 'press', mod: 'arena', node: 'go' }

  // With no player there is nobody to press.
  panel.webview.ask(press)
  expect(player.press).not.toHaveBeenCalled()
  join(session, 2)
  panel.webview.ask(press)
  panel.webview.ask({ type: 'command', line: '/vote' })
  const value = { case: 'on', value: true }
  panel.webview.ask({ type: 'change', mod: 'arena', node: 'ready', value })
  const rows = { first: 20, count: 10, focus: 'x' }
  panel.webview.ask({ type: 'window', mod: 'arena', node: 'list', ...rows })
  expect(player.press.mock.calls).toEqual([[2, 'arena', 'go']])
  expect(player.command.mock.calls).toEqual([['/vote']])
  expect(player.change.mock.calls).toEqual([[2, 'arena', 'ready', value]])
  expect(player.window.mock.calls).toEqual([[2, 'arena', 'list', 20, 10, 'x']])
  panel.webview.ask({ type: 'run' })
  expect(shown.commands).toEqual([['modlock.run']])
})

test('a closed view opens again, and runs only its own script', () => {
  const { session, view, panel, posted } = opened()
  panel.closed.fire()
  session.start()
  expect(posted()).toEqual([])
  view.show()
  expect(shown.panels).toHaveLength(2)

  // Each page has its own nonce, which its style and script carry.
  const nonce = (html: string) => /script-src 'nonce-([^']+)'/.exec(html)?.[1]
  const [first, second] = shown.panels.map(({ webview }) => webview.html)
  expect(nonce(first!)).toBeTruthy()
  expect(nonce(first!)).not.toBe(nonce(second!))
  expect(first).toContain(`<script nonce="${nonce(first!)}"`)
  expect(first).toContain('/extension/dist/player-view.js')
})
