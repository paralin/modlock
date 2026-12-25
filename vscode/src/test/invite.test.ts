import { beforeEach, expect, test } from 'bun:test'

import type { Hosting } from '../../../cli/cli.pb.js'
import { answers, installVscode, shown } from './vscode.js'

const { copyInvite, offerInvite } = await import('../invite.js')

beforeEach(installVscode)

/** lobby is a session friends join by link. */
const lobby = (value: string): Hosting => ({
  joinCode: 'abc',
  lobby: { case: 'lobbyUrl', value },
})

test('each new lobby link is offered once', async () => {
  answers.choice = 'Copy Link'
  offerInvite(undefined, { joinCode: 'abc' })
  expect(shown.messages).toHaveLength(0)
  offerInvite({ joinCode: 'abc' }, lobby('steam://one'))
  offerInvite(lobby('steam://one'), lobby('steam://one'))
  expect(shown.messages).toHaveLength(1)
  await Promise.resolve()
  await Promise.resolve()
  expect(shown.clipboard).toBe('steam://one')

  // A lobby that opens again has another link, and no answer copies nothing.
  answers.choice = undefined
  offerInvite(lobby('steam://one'), lobby('steam://two'))
  await Promise.resolve()
  await Promise.resolve()
  expect(shown.messages).toHaveLength(2)
  expect(shown.clipboard).toBe('steam://one')
})

test('the invite is the link, or the join code without a lobby', async () => {
  await copyInvite(undefined)
  expect(shown.messages).toEqual([])
  await copyInvite(lobby('steam://one'))
  expect(shown.clipboard).toBe('steam://one')
  await copyInvite({
    joinCode: 'abc',
    lobby: { case: 'reconnecting', value: true },
  })
  expect(shown.clipboard).toBe('abc')
  expect(shown.messages).toEqual([
    'Copied the lobby link',
    'Copied the join code',
  ])
})
