import { afterAll, beforeAll, beforeEach, expect, test } from 'bun:test'
import { mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

import { answers, installVscode, shown } from './vscode.js'

const { pickProject } = await import('../project.js')

/** root holds the test's mods: two beside each other, and one in the first. */
let root = ''
const dirs = { arena: '', nested: '', shop: '' }
beforeAll(async () => {
  root = await mkdtemp(join(tmpdir(), 'modlock-project-'))
  dirs.arena = join(root, 'arena')
  dirs.nested = join(root, 'arena', 'mods', 'nested')
  dirs.shop = join(root, 'arena-shop')
  for (const [slug, dir] of Object.entries(dirs)) {
    await mkdir(dir, { recursive: true })
    const name = slug === 'shop' ? '' : `The ${slug}`
    await writeFile(join(dir, 'mod.json'), JSON.stringify({ slug, name }))
  }
})
afterAll(() => rm(root, { recursive: true, force: true }))

beforeEach(() => {
  installVscode()
  answers.files = Object.values(dirs).map((dir) => join(dir, 'mod.json'))
})

test('the project around the open file is the innermost one', async () => {
  answers.active = join(dirs.nested, 'src', 'main.ts')
  expect((await pickProject())?.dir).toBe(dirs.nested)
  answers.active = join(dirs.arena, 'mod.json')
  expect((await pickProject())?.dir).toBe(dirs.arena)

  // A folder whose name only starts the same is outside it.
  answers.active = join(`${dirs.arena}-notes`, 'todo.md')
  expect(await pickProject()).toBeUndefined()
})

test('the creator chooses when no open file decides', async () => {
  answers.active = join(root, 'notes.md')
  answers.pick = (labels) => labels.indexOf('shop')
  const picked = await pickProject()
  expect(picked?.dir).toBe(dirs.shop)
  expect(picked?.manifest.slug).toBe('shop')
  answers.pick = () => -1
  expect(await pickProject()).toBeUndefined()

  // One project needs no choice, and none is an error.
  answers.files = [join(dirs.nested, 'mod.json')]
  expect((await pickProject())?.dir).toBe(dirs.nested)
  expect(shown.errors).toEqual([])
  answers.files = []
  expect(await pickProject()).toBeUndefined()
  expect(shown.errors).toHaveLength(1)
})
