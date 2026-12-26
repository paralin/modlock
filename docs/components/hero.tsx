import { ArrowRight, ArrowUpRight } from 'lucide-react'
import Link from 'next/link'
import type { ReactNode } from 'react'

import { repositoryUrl } from '@/lib/site'

/**
 * Hero opens the home page: what Modlock is and where to start on the left,
 * and the source example it wraps, with its language tabs, on the right.
 */
export function Hero({ children }: { children?: ReactNode }) {
  return (
    <section className="home-hero not-prose" aria-labelledby="home-title">
      <div className="home-hero-grid">
        <div className="home-hero-copy">
          <p className="home-eyebrow">Open source · MIT</p>
          <h1 id="home-title" className="home-title">
            Custom game modes for Deadlock
          </h1>
          <p className="home-lead">
            Write a mod in TypeScript, JavaScript, Luau, Python or Go. The game
            server runs it in a WASM sandbox, and <code>modlock dev</code>{' '}
            rebuilds and reloads on every save.
          </p>
          <div className="home-actions">
            <Link
              href="/start/install"
              className="home-button"
              data-variant="primary"
            >
              Get started
              <ArrowRight aria-hidden="true" />
            </Link>
            <Link href="/patterns" className="home-button">
              Browse patterns
            </Link>
            <a href={repositoryUrl} className="home-button">
              GitHub
              <ArrowUpRight aria-hidden="true" />
            </a>
          </div>
        </div>
        {children && <div className="home-hero-code">{children}</div>}
      </div>
    </section>
  )
}

/** primary are the two ways into the docs a working modder uses most. */
const primary = [
  {
    href: '/patterns',
    title: 'Patterns',
    body: 'Code examples for chat commands, inputs, scoring, races and rotations.',
  },
  {
    href: '/reference/game-types',
    title: 'Reference',
    body: 'Player fields, input masks and method signatures.',
  },
]

/** secondary are the places to start and learn. */
const secondary = [
  { href: '/start/install', title: 'Install', body: 'Get the modlock CLI.' },
  {
    href: '/start/first-mod',
    title: 'Your first mod',
    body: 'Change a command and reload on save.',
  },
  {
    href: '/start/tutorial',
    title: 'Tutorial',
    body: 'Build a brawl mode from start to finish.',
  },
  {
    href: '/languages/typescript',
    title: 'Languages',
    body: 'TypeScript, Luau, Python and Go libraries.',
  },
  {
    href: '/guides/events',
    title: 'Guides',
    body: 'Players, timers, damage and the world.',
  },
  { href: '/reference/cli', title: 'CLI', body: 'Every modlock command.' },
]

/** HomeRoutes lists the docs' sections on the home page, most used first. */
export function HomeRoutes() {
  return (
    <nav className="home-routes not-prose" aria-label="Documentation">
      <ul className="home-primary">
        {primary.map((route) => (
          <li key={route.href}>
            <Link href={route.href} className="home-card">
              <span className="home-card-title">
                {route.title}
                <ArrowRight aria-hidden="true" />
              </span>
              <span className="home-card-body">{route.body}</span>
            </Link>
          </li>
        ))}
      </ul>
      <p className="home-routes-label">Start and guides</p>
      <ul className="home-secondary">
        {secondary.map((route) => (
          <li key={route.href}>
            <Link href={route.href} className="home-link">
              <span className="home-link-title">{route.title}</span>
              <span className="home-link-body">{route.body}</span>
            </Link>
          </li>
        ))}
      </ul>
    </nav>
  )
}
