import { afterEach, beforeEach, expect, mock, spyOn, test } from 'bun:test'
import { mkdir, mkdtemp, readdir, readFile, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import type { ExtensionContext } from 'vscode'

import { answers, installVscode, setSetting, shown } from './vscode.js'

const { Modlock } = await import('../modlock.js')
const { Updates } = await import('../updates.js')

/** storage is the extension's own folder, new for each test. */
let storage = ''
/** asked is each address downloaded, and status how the release answers. */
let asked: string[] = []
let status = 200
let fetching: { mockRestore(): void }

beforeEach(async () => {
  installVscode()
  storage = await mkdtemp(join(tmpdir(), 'modlock-storage-'))
  asked = []
  status = 200
  fetching = spyOn(globalThis, 'fetch').mockImplementation(((url: unknown) => {
    asked.push(String(url))
    return Promise.resolve(new Response(`binary ${asked.length}`, { status }))
  }) as typeof fetch)
})
afterEach(async () => {
  fetching.mockRestore()
  await rm(storage, { recursive: true, force: true })
})

/** installed is the extension at version, and the PATH it gives terminals. */
function installed(version: string) {
  const state = new Map<string, unknown>()
  const path: string[] = []
  const modlock = new Modlock({
    extension: { packageJSON: { version } },
    subscriptions: [],
    globalStorageUri: { fsPath: storage },
    globalState: {
      get: (key: string) => state.get(key),
      update: (key: string, value: unknown) =>
        Promise.resolve(void state.set(key, value)),
    },
    environmentVariableCollection: {
      clear: () => path.splice(0),
      prepend: (_name: string, value: string) => path.splice(0, 1, value),
    },
  } as unknown as ExtensionContext)
  return { modlock, path }
}

/** failure returns why asked failed, or empty when it did not. */
const failure = (asked: Promise<unknown>) => asked.then(() => '', String)

test("the first run downloads the extension's own release, once", async () => {
  await mkdir(join(storage, '0.1.9'))
  await mkdir(join(storage, 'notes'))
  const { modlock, path } = installed('0.1.10')
  const [binary, again] = await Promise.all([modlock.path(), modlock.path()])
  expect(again).toBe(binary)
  expect(await readFile(binary, 'utf8')).toBe('binary 1')
  expect(asked).toHaveLength(1)
  expect(asked[0]).toContain('/download/v0.1.10/modlock-')

  // Other releases go, and what is not a release stays.
  expect((await readdir(storage)).sort()).toEqual(['0.1.10', 'notes'])
  expect(path[0]).toStartWith(join(storage, '0.1.10'))

  // The next window finds the file in place.
  await installed('0.1.10').modlock.path()
  expect(asked).toHaveLength(1)
})

test('a failed download leaves nothing and is tried again', async () => {
  const { modlock } = installed('0.1.10')
  status = 404
  expect(await failure(modlock.path())).toContain('404')
  expect(await readdir(storage)).toEqual([])
  status = 200
  expect(await readFile(await modlock.path(), 'utf8')).toBe('binary 2')
})

test('an update moves only to a newer release', async () => {
  const { modlock } = installed('0.1.10')
  await modlock.path()
  for (const old of ['v0.1.10', 'v0.1.9', '0.0.99', 'v1.0', 'latest', '']) {
    expect([old, await modlock.update(old)]).toEqual([old, false])
  }
  expect(asked).toHaveLength(1)

  // Parts compare as numbers, so 0.2.0 is after 0.1.10. The next run uses it.
  expect(await modlock.update('v0.2.0')).toBe(true)
  expect(modlock.commandLine()).toBe('0.2.0')
  expect(await modlock.path()).toContain(join(storage, '0.2.0'))
  expect(await readdir(storage)).toEqual(['0.2.0'])
})

test("a creator's own command line is run as it is", async () => {
  const { modlock, path } = installed('0.1.10')
  await modlock.path()
  expect(path).toHaveLength(1)

  // The setting takes the managed one off the terminals' PATH.
  setSetting('modlock.path', '/opt/modlock')
  expect(await modlock.path()).toBe('/opt/modlock')
  expect(path).toEqual([])
  expect(asked).toHaveLength(1)
})

test('a new release installs itself, or is offered once', async () => {
  const { modlock } = installed('0.1.10')
  const run = mock(() => Promise.resolve(0))
  const updates = new Updates(modlock, run)
  await updates.follow({ latest: 'v0.1.11', current: 'v0.1.10' })
  await updates.follow({ latest: 'v0.1.11', current: 'v0.1.10' })
  await updates.follow({})
  expect(modlock.commandLine()).toBe('0.1.11')
  expect(asked).toHaveLength(1)
  expect(shown.messages).toEqual([])

  // With updates off it waits for the creator's word.
  setSetting('modlock.autoUpdate', false)
  await updates.follow({ latest: 'v0.1.12', current: 'v0.1.11' })
  await updates.follow({ latest: 'v0.1.12', current: 'v0.1.11' })
  expect(shown.messages).toHaveLength(1)
  expect(modlock.commandLine()).toBe('0.1.11')
  answers.choice = 'Update'
  await updates.follow({ latest: 'v0.1.13', current: 'v0.1.11' })
  expect(modlock.commandLine()).toBe('0.1.13')
  expect(run).not.toHaveBeenCalled()
})

test("a creator's own command line updates itself", async () => {
  const { modlock } = installed('0.1.10')
  answers.settings.set('modlock.path', '/opt/modlock')
  let code = 1
  const ran: string[][] = []
  const updates = new Updates(modlock, (args) => {
    ran.push(args)
    return Promise.resolve(code)
  })

  // A failed update may be tried again when the release is next reported.
  const update = { latest: 'v0.1.11', current: 'v0.1.10' }
  expect(await failure(updates.follow(update))).toContain('could not update')
  code = 0
  await updates.follow(update)
  await updates.follow(update)
  expect(ran).toEqual([['update'], ['update']])
  expect(asked).toEqual([])
})
