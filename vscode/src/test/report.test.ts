import { beforeEach, expect, test } from 'bun:test'

import { ReviewState } from '../../../publish/publish.pb.js'
import type { HostEvent } from '../../../src/host_app/control/control.pb.js'
import type { StackFrame } from '../../../src/wasm/profile/profile.pb.js'
import { answers, installVscode, shown } from './vscode.js'

const { Report } = await import('../report.js')

beforeEach(installVscode)

/** host reports one event from the server. */
const host = (report: InstanceType<typeof Report>, body: HostEvent['body']) =>
  report.event({ body: { case: 'host', value: { body } } })

test("a build's problems replace the last build's", () => {
  const report = new Report()
  const diagnostics = [
    { file: '/work/a.ts', line: 3, column: 5, message: 'one', source: 'ts' },
    { file: '/work/a.ts', message: 'two', code: 'TS1' },
    { file: '/work/b.ts', line: 1, column: 1, message: 'three' },
  ]
  report.event({
    body: { case: 'built', value: { ok: false, error: 'types', diagnostics } },
  })

  // The editor counts lines from zero, and a problem with no line is at the
  // top of its file.
  const problems = shown.problems.get('modlock')!
  expect([...problems.keys()]).toEqual(['/work/a.ts', '/work/b.ts'])
  expect(problems.get('/work/a.ts')).toMatchObject([
    { range: { line: 2, column: 4 }, message: 'one', source: 'ts' },
    { range: { line: 0, column: 0 }, message: 'two', code: 'TS1' },
  ])
  expect(shown.output).toEqual(['The build failed: types'])
  expect(shown.status.text).toBe('$(error) Modlock: build failed')

  report.event({ body: { case: 'built', value: { ok: true } } })
  expect(problems.size).toBe(0)
  expect(shown.status.text).toBe('$(check) Modlock: built')
})

test('a slow frame warns on the hottest line of the mod', () => {
  const report = new Report()
  const frames: StackFrame[] = [
    { function: 'sort' },
    { function: 'update', file: '/work/src/main.ts', line: 12, column: 3 },
  ]
  const slow = (value: object) =>
    host(report, { case: 'slowFrame', value: { mod: 'arena', ...value } })
  slow({
    report: {
      tookMicros: 20_500n,
      hostMicros: 1_499n,
      skipped: 3,
      samples: { total: 10, stacks: [{ samples: 7, frames }] },
    },
  })
  expect(shown.output).toEqual([
    '[arena] A frame took 21 ms, 1 ms of it in host calls; the mod skipped 3 frames to make up for slow ones.',
    '  7 of 10 samples in sort < update (src/main.ts:12)',
  ])
  const warnings = shown.problems.get('modlock-slow')!
  expect(warnings.get('/work/src/main.ts')).toMatchObject([
    { range: { line: 11, column: 2 }, severity: 'warning', source: 'arena' },
  ])

  // A frame with no line to blame takes the warning away.
  slow({ report: { tookMicros: 9_000n } })
  expect(shown.output.at(-1)).toBe('[arena] A frame took 9 ms.')
  expect(warnings.size).toBe(0)
})

test('the status bar says where the mods run', () => {
  const report = new Report()
  expect(shown.status).toMatchObject({ command: 'modlock.run' })
  host(report, { case: 'ready', value: { map: 'street' } })
  expect(shown.status).toMatchObject({
    text: '$(vm-running) Modlock: street',
    command: 'modlock.showOutput',
  })

  // Without the game, the Player View is where to look.
  report.event({ body: { case: 'sandbox', value: { reason: 'no game' } } })
  host(report, { case: 'ready', value: {} })
  expect(shown.status).toMatchObject({
    text: '$(beaker) Modlock: sandbox',
    command: 'modlock.showPlayerView',
  })

  // The next session starts out in the game again.
  report.idle()
  host(report, { case: 'started', value: { mod: 'arena' } })
  expect(shown.status.text).toBe('$(vm-running) Modlock: arena started')
})

test('a release says when players can have it', async () => {
  const report = new Report()
  const published = (reviewState: ReviewState, reviewNote = '') =>
    report.event({
      body: {
        case: 'published',
        value: {
          release: { slug: 'arena', version: '1.2.0', reviewState, reviewNote },
        },
      },
    })
  answers.choice = 'Open Page'
  published(ReviewState.APPROVED)
  published(ReviewState.PENDING)
  published(ReviewState.REJECTED, 'no license')
  await Promise.resolve()
  await Promise.resolve()
  expect(shown.messages).toEqual([
    'Published arena 1.2.0; players can install it now.',
    'Published arena 1.2.0; it appears once a reviewer approves it.',
  ])
  expect(shown.errors).toEqual(['arena 1.2.0 was rejected: no license'])

  // Only the approved one has a page to open.
  expect(shown.opened).toHaveLength(1)
  expect(shown.opened[0]).toEndWith('/mods/arena')
})
