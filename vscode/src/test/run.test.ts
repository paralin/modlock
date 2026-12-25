import { afterAll, beforeAll, expect, test } from 'bun:test'
import { chmod, mkdtemp, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

import type { Event } from '../../../cli/cli.pb.js'
import { Run } from '../run.js'

/** dir holds a stand-in for the modlock command line. */
let dir = ''
let binary = ''
beforeAll(async () => {
  dir = await mkdtemp(join(tmpdir(), 'modlock-run-'))
  binary = join(dir, 'modlock')
  const script = `#!/bin/sh
echo '{"note":"ready","fromTheFuture":1}'
echo "plain $*"
echo '{"note":' >&2
while read -r line; do echo "heard $line"; done
exit 3
`
  await writeFile(binary, script)
  await chmod(binary, 0o755)
})
afterAll(() => rm(dir, { recursive: true, force: true }))

/** listening keeps what a run reports. */
function listening() {
  const events: Event[] = []
  const lines: string[] = []
  return {
    events,
    lines,
    event: (event: Event) => events.push(event),
    text: (line: string) => lines.push(line),
  }
}

test.skipIf(process.platform === 'win32')(
  'a run reports events and other output until its input closes',
  async () => {
    const heard = listening()
    const run = new Run(binary, ['play', '--lobby'], dir, heard)
    run.send({ body: { case: 'command', value: '/hello' } })
    run.stop()
    expect(await run.done).toBe(3)

    // An event a newer command line extends is still an event.
    expect(heard.events).toMatchObject([
      { body: { case: 'note', value: 'ready' } },
    ])
    expect(heard.lines.sort()).toEqual([
      'heard {"command":"/hello"}',
      'plain --json play --lobby',
      '{"note":',
    ])
  },
)

test('a command line that cannot start says so', async () => {
  const heard = listening()
  const run = new Run(join(dir, 'missing'), [], dir, heard)
  expect(await run.done).toBe(1)
  expect(heard.lines).toHaveLength(1)
  expect(heard.lines[0]).toStartWith('modlock could not start:')
})
