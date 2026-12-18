/** siteName is the product's name, shown in the navigation and page titles. */
export const siteName = 'Modlock'

/** homeTitle is the home page title shown in search results and browser tabs. */
export const homeTitle = 'Make Deadlock mods with Modlock'

/** siteUrl is the canonical origin where the documentation is served. */
export const siteUrl = 'https://docs.hyperline.gg'

/** siteDescription is the one-line summary search engines show. */
export const siteDescription =
  'Custom game modes for Deadlock, in a language you already know.'

/** basePath is the path the site is served under, without a trailing slash. */
export const basePath = process.env.NEXT_PUBLIC_BASE_PATH ?? ''

/** repository locates the source on GitHub. */
export const repository = {
  user: 'paralin',
  repo: 'modlock',
  /** Preview builds link to the same revision as the rendered pages. */
  branch: process.env.DOCS_SOURCE_REF || 'master',
  /** contentDir is the content directory's path in the repository. */
  contentDir: 'docs/content',
}

/** repositoryUrl is the repository's page on GitHub. */
export const repositoryUrl = `https://github.com/${repository.user}/${repository.repo}`

/** markdownRoute is where each page's Markdown source is served. */
export const markdownRoute = '/llms.mdx'

/** markdownSegments returns the path of a page's Markdown under markdownRoute. */
export function markdownSegments(page: { slugs: string[] }): string[] {
  return [...page.slugs, 'content.md']
}
