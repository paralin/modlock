// Run after bun run build. It checks what search engines read from the export.
import { readdir, readFile } from 'node:fs/promises'

import { homeTitle, siteUrl } from './lib/site'

/** problems collects every finding so one run reports them all. */
const problems: string[] = []

/** expectEqual records a problem when a value differs from the expected one. */
function expectEqual(what: string, actual: string, expected: string) {
  if (actual !== expected)
    problems.push(`${what}: got "${actual}", want "${expected}"`)
}

// Each exported page is served at its path without the .html suffix.
const files = (await readdir('out', { recursive: true }))
  .map((file) => file.replaceAll('\\', '/'))
  .filter(
    (file) =>
      file.endsWith('.html') && !['404.html', '_not-found.html'].includes(file),
  )
  .sort()
if (!files.length) throw new Error('Build the docs first')

// Every page names its own address as its one canonical URL.
const pages: string[] = []
for (const file of files) {
  const path = file === 'index.html' ? '' : file.slice(0, -'.html'.length)
  const url = new URL(path, siteUrl).href
  pages.push(url)
  const html = await readFile(`out/${file}`, 'utf8')
  const links = [
    ...html.matchAll(/<link rel="canonical" href="([^"]*)"\/?>/g),
  ].map((match) => (URL.canParse(match[1]) ? new URL(match[1]).href : match[1]))
  expectEqual(`${file} canonical`, links.join(' '), url)
}

// The home page's title says what a searcher asks for.
const home = await readFile('out/index.html', 'utf8')
expectEqual(
  'index.html title',
  home.match(/<title>([^<]*)<\/title>/)?.[1] ?? '',
  homeTitle,
)

// The sitemap lists exactly the exported pages.
const sitemap = await readFile('out/sitemap.xml', 'utf8')
const listed = [...sitemap.matchAll(/<loc>([^<]*)<\/loc>/g)].map(
  (match) => match[1],
)
expectEqual(
  'sitemap.xml pages',
  listed.toSorted().join(' '),
  pages.toSorted().join(' '),
)

// robots.txt lets crawlers in and points them at the sitemap.
const robots = (await readFile('out/robots.txt', 'utf8'))
  .split('\n')
  .filter(Boolean)
expectEqual(
  'robots.txt',
  robots.join(' | '),
  `User-Agent: * | Allow: / | Sitemap: ${siteUrl}/sitemap.xml`,
)

// Report every finding and fail when there is one.
for (const problem of problems) console.error(problem)
if (problems.length) process.exitCode = 1
else console.log('Checked', files.length, 'pages, sitemap.xml and robots.txt')
