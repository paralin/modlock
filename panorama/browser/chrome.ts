// Runs a test's page in a real Chrome, for what a document without layout or
// pictures cannot show.
import { mkdtemp, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

/** chrome is the Chrome to run pages in: CHROME, or one on the path. */
export const chrome =
  process.env.CHROME ??
  ['google-chrome', 'chromium', 'chrome-headless-shell']
    .map((name) => Bun.which(name))
    .find((path) => path)

/** Served is what a page gets: its input, and the answers to its requests. */
interface Served {
  /** input is what the page finds in globalThis.input. */
  readonly input?: unknown
  /** answer answers a request for any path but the page's own. */
  readonly answer?: (path: string) => Response
}

/**
 * reported opens the script at entry in Chrome, with panels.css, and returns
 * the JSON the script posts to /report.
 */
export async function reported<T>(entry: string, served: Served): Promise<T> {
  // Write the page with its script and styles inside.
  const built = await Bun.build({
    entrypoints: [join(import.meta.dir, entry)],
    format: 'iife',
  })
  const script = (await built.outputs[0]?.text()) ?? ''
  const styles = await Bun.file(join(import.meta.dir, 'panels.css')).text()
  const input = JSON.stringify(served.input ?? null)
  const page =
    `<!doctype html><style>${styles}</style><body>` +
    `<script>globalThis.input = ${input.replaceAll('<', '\\u003c')}</script>` +
    `<script>${script.replaceAll('</script', '<\\/script')}</script>`

  // Serve it from this computer alone, on any free port, and wait for its
  // report.
  const { promise, resolve } = Promise.withResolvers<T>()
  const server = Bun.serve({
    hostname: '127.0.0.1',
    port: 0,
    async fetch(request) {
      const { pathname } = new URL(request.url)
      if (pathname === '/')
        return new Response(page, { headers: { 'content-type': 'text/html' } })
      if (pathname === '/report') {
        resolve((await request.json()) as T)
        return new Response()
      }
      return served.answer?.(pathname) ?? new Response('', { status: 404 })
    },
  })

  // Open the page, and close the browser once the report has come. A browser
  // with no debugging port leaves as soon as the page loads.
  const profile = await mkdtemp(join(tmpdir(), 'modlock-chrome-'))
  const run = Bun.spawn(
    [
      chrome ?? '',
      '--headless',
      '--no-sandbox',
      '--disable-gpu',
      '--no-first-run',
      '--remote-debugging-port=0',
      `--user-data-dir=${profile}`,
      server.url.href,
    ],
    { stdout: 'ignore', stderr: 'ignore' },
  )
  const left = run.exited.then((code) => {
    throw new Error(`the browser left with ${code} before the page reported`)
  })
  try {
    return await Promise.race([promise, left])
  } finally {
    run.kill()
    await run.exited
    await server.stop(true)
    await rm(profile, { recursive: true, force: true, maxRetries: 5 })
  }
}
