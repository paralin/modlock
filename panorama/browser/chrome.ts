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
  // Serve the page, and wait for its report.
  const { promise, resolve } = Promise.withResolvers<T>()
  await using page = await serve(entry, served, (report) => {
    resolve(report as T)
  })

  // Close the browser once the report has come. A browser with no debugging
  // port leaves as soon as the page loads.
  await using run = await launch(page.url, '--remote-debugging-port=0')
  const left = run.exited.then((code) => {
    throw new Error(`the browser left with ${code} before the page reported`)
  })
  return await Promise.race([promise, left])
}

/**
 * pictured opens the script at entry in Chrome, with panels.css, and returns a
 * PNG of the window once the page has loaded.
 */
export async function pictured(
  entry: string,
  served: Served,
  [width, height]: readonly [number, number],
): Promise<Uint8Array> {
  // Chrome leaves by itself once it has written the picture.
  const directory = await mkdtemp(join(tmpdir(), 'modlock-picture-'))
  const path = join(directory, 'page.png')
  try {
    await using page = await serve(entry, served)
    await using run = await launch(
      page.url,
      `--screenshot=${path}`,
      `--window-size=${width},${height}`,
    )
    await run.exited
    return await Bun.file(path).bytes()
  } finally {
    await rm(directory, { recursive: true, force: true })
  }
}

/** serve serves the page of a script from this computer alone, on a free port. */
async function serve(
  entry: string,
  served: Served,
  report?: (value: unknown) => void,
): Promise<{ readonly url: string } & AsyncDisposable> {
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

  // Answer with it, and take its report.
  const server = Bun.serve({
    hostname: '127.0.0.1',
    port: 0,
    async fetch(request) {
      const { pathname } = new URL(request.url)
      if (pathname === '/')
        return new Response(page, { headers: { 'content-type': 'text/html' } })
      if (pathname === '/report') {
        report?.(await request.json())
        return new Response()
      }
      return served.answer?.(pathname) ?? new Response('', { status: 404 })
    },
  })
  return {
    url: server.url.href,
    [Symbol.asyncDispose]: () => server.stop(true),
  }
}

/** launch opens url in a Chrome with a profile of its own. */
async function launch(
  url: string,
  ...options: string[]
): Promise<{ readonly exited: Promise<number> } & AsyncDisposable> {
  const profile = await mkdtemp(join(tmpdir(), 'modlock-chrome-'))
  const run = Bun.spawn(
    [
      chrome ?? '',
      '--headless',
      '--no-sandbox',
      '--disable-gpu',
      '--no-first-run',
      ...options,
      `--user-data-dir=${profile}`,
      url,
    ],
    { stdout: 'ignore', stderr: 'ignore' },
  )
  return {
    exited: run.exited,
    async [Symbol.asyncDispose]() {
      run.kill()
      await run.exited
      await rm(profile, { recursive: true, force: true, maxRetries: 5 })
    },
  }
}
