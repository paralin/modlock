// Run after bun run build. Install the browser once with bunx playwright install chromium.
import { readdir } from 'node:fs/promises'
import { chromium } from 'playwright'

// Measure text fragments rather than counting characters. A line can contain
// several links and code spans with different font sizes and baselines.
function shortLines() {
  const problems = []
  for (const p of document.querySelectorAll<HTMLElement>('article .prose p')) {
    if (
      !p.clientWidth ||
      p.closest('pre, table, figure') ||
      p.querySelector('br')
    )
      continue

    // Merge text fragments by vertical midpoint, ignoring spaces and hidden languages.
    const lines: { middle: number; left: number; right: number }[] = []
    const walker = document.createTreeWalker(p, NodeFilter.SHOW_TEXT)
    const range = document.createRange()
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      if (!node.textContent?.trim()) continue
      range.selectNodeContents(node)
      for (const rect of range.getClientRects()) {
        if (!rect.width) continue
        const middle = rect.y + rect.height / 2
        const line = lines.at(-1)
        if (!line || Math.abs(middle - line.middle) > rect.height / 2) {
          lines.push({ middle, left: rect.left, right: rect.right })
        } else {
          line.left = Math.min(line.left, rect.left)
          line.right = Math.max(line.right, rect.right)
        }
      }
    }

    // A trailing fragment shorter than one sixth of the measure looks stranded.
    const last = lines.at(-1)
    if (!last || lines.length < 2) continue
    const ratio = (last.right - last.left) / p.clientWidth
    if (ratio < 1 / 6)
      problems.push(
        Math.round(ratio * 100) +
          '% …' +
          p.innerText.slice(-68).replace(/\s+/g, ' '),
      )
  }
  return problems
}

// Serve only the local export. The static HTML and its local fonts are enough
// to measure prose without a running preview server or third-party requests.
const files = (await readdir('out', { recursive: true })).filter(
  (f) => f.endsWith('.html') && !['404.html', '_not-found.html'].includes(f),
)
if (!files.length) throw new Error('Build the docs first')
const browser = await chromium.launch()
let checked = 0
try {
  for (const width of [1440, 390]) {
    const page = await browser.newPage({
      javaScriptEnabled: false,
      viewport: { width, height: 900 },
    })
    await page.route('**/*', (route) => {
      const url = new URL(route.request().url())
      if (url.origin !== 'http://docs.test') return route.abort()
      return route.fulfill({ path: 'out' + url.pathname })
    })
    for (const file of files.sort()) {
      await page.goto('http://docs.test/' + file)

      await page.evaluate(async () => {
        await document.fonts.ready
      })
      const issues = await page.evaluate(shortLines)
      for (const issue of issues) {
        console.error(file, width, issue)
        process.exitCode = 1
      }
      checked++
    }
    await page.close()
  }
  console.log('Checked', checked, 'page layouts')
} finally {
  await browser.close()
}
