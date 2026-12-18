import {
  DocsBody,
  DocsDescription,
  DocsPage,
  DocsTitle,
} from 'fumadocs-ui/layouts/docs/page'
import { createRelativeLink } from 'fumadocs-ui/mdx'
import type { Metadata } from 'next'
import { notFound } from 'next/navigation'

import { getMDXComponents } from '@/components/mdx'
import {
  basePath,
  homeTitle,
  markdownRoute,
  markdownSegments,
  repository,
  repositoryUrl,
} from '@/lib/site'
import { source } from '@/lib/source'

export default async function Page(props: PageProps<'/[[...slug]]'>) {
  // A path with no page is the not-found page.
  const { slug } = await props.params
  const page = source.getPage(slug)
  if (!page) {
    notFound()
  }

  // Link to the exported Markdown and the source MDX on GitHub.
  const MDX = page.data.body
  const markdownUrl = [
    basePath + markdownRoute,
    ...markdownSegments(page),
  ].join('/')
  const sourceUrl = `${repositoryUrl}/blob/${repository.branch}/${repository.contentDir}/${encodeURI(page.path)}`

  // The home page opens with its own hero in place of the title and controls.
  const home = page.slugs.length === 0

  // Patterns put the sample and its copy button directly below the title.
  const pattern = page.slugs[0] === 'patterns'

  // The page draws its title, the controls and then the body.
  return (
    <DocsPage
      toc={page.data.toc}
      tableOfContent={{ style: 'block', single: true }}
      tableOfContentPopover={{ style: 'block' }}
      full={pattern || page.data.full}
      className={pattern ? 'pattern' : undefined}
    >
      {!home && (
        <>
          <DocsTitle>{page.data.title}</DocsTitle>
          <DocsDescription className="mb-0">
            {page.data.description}
          </DocsDescription>
          {!pattern && (
            <div className="flex flex-wrap items-center gap-4 border-b pb-6 text-sm">
              <a className="py-1 hover:underline" href={markdownUrl}>
                Open Markdown
              </a>
              <a className="py-1 hover:underline" href={sourceUrl}>
                Open on GitHub
              </a>
            </div>
          )}
        </>
      )}
      <DocsBody>
        <MDX
          components={getMDXComponents({ a: createRelativeLink(source, page) })}
        />
      </DocsBody>
    </DocsPage>
  )
}

export function generateStaticParams() {
  return source.generateParams()
}

export async function generateMetadata(
  props: PageProps<'/[[...slug]]'>,
): Promise<Metadata> {
  // Resolve the requested page and emit its title and canonical URL.
  const { slug } = await props.params
  const page = source.getPage(slug)
  if (!page) {
    notFound()
  }
  const home = page.slugs.length === 0
  return {
    title: home ? { absolute: homeTitle } : page.data.title,
    description: page.data.description,
    alternates: { canonical: page.url },
  }
}
