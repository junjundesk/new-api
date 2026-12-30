/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import '@testing-library/jest-dom/vitest'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import { act, cleanup, render, screen } from '@testing-library/react'
import { createInstance } from 'i18next'
import type { ReactNode } from 'react'
import { I18nextProvider } from 'react-i18next'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { Hero } from '../components/sections/hero'
import { Stats } from '../components/sections/stats'

// The hero renders provider logos from @lobehub/icons, whose emoji/icon
// runtime cannot be transformed under jsdom.
vi.mock('@lobehub/icons', () => ({
  CherryStudio: { Color: () => <span data-testid='cherry-icon' /> },
}))
vi.mock('@lobehub/fluent-emoji', () => ({}))

const i18n = createInstance()
await i18n.init({
  lng: 'en',
  resources: { en: { translation: {} } },
  interpolation: { escapeValue: false },
})

const clients: QueryClient[] = []

/**
 * Mount the hero inside a router whose route set covers every link the hero
 * emits, so `<Link>` resolves instead of throwing.
 */
async function renderHero(element: ReactNode) {
  const client = new QueryClient({
    defaultOptions: { queries: { enabled: false, retry: false } },
  })
  clients.push(client)

  const root = createRootRoute({ component: Outlet })
  const paths = ['/', '/sign-up', '/sign-in', '/pricing', '/dashboard']
  const routes = paths.map((path) =>
    createRoute({
      getParentRoute: () => root,
      path: path as '/',
      component: () => <I18nextProvider i18n={i18n}>{element}</I18nextProvider>,
    })
  )
  const router = createRouter({
    routeTree: root.addChildren(routes),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })

  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  await act(async () => {
    await router.load()
  })
}

afterEach(() => {
  cleanup()
  for (const client of clients.splice(0)) client.clear()
  vi.clearAllMocks()
})

describe('Hero marketing composition', () => {
  it('renders the display headline with the gradient accent line', async () => {
    await renderHero(<Hero />)

    const heading = screen.getByRole('heading', { level: 1 })
    expect(heading).toHaveClass('marketing-h1')
    expect(heading.querySelector('.marketing-gradient-text')).not.toBeNull()
  })

  it('uses pill CTA buttons instead of console button geometry', async () => {
    await renderHero(<Hero />)

    const getStarted = screen.getByRole('button', { name: /Get Started/ })
    expect(getStarted).toHaveClass('marketing-btn')
    expect(getStarted).toHaveClass('marketing-btn-primary')

    const pricing = screen.getByRole('button', { name: /View Pricing/ })
    expect(pricing).toHaveClass('marketing-btn-ghost')
  })

  it('renders the trust line directly below the CTA row', async () => {
    await renderHero(<Hero />)

    expect(screen.getByText('Self-host in one command')).toBeInTheDocument()
    expect(screen.getByText('Open source')).toBeInTheDocument()
    expect(screen.getByText('No credit card required')).toBeInTheDocument()
  })

  it('routes an authenticated visitor to the dashboard instead of sign-up', async () => {
    await renderHero(<Hero isAuthenticated />)

    expect(
      screen.getByRole('button', { name: /Go to Dashboard/ })
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /Get Started/ })
    ).not.toBeInTheDocument()
  })
})

describe('Stats band', () => {
  it('renders as a tinted marketing band with four counters', () => {
    const { container } = render(<Stats />)

    expect(container.firstElementChild).toHaveClass('marketing-band')
    expect(container.querySelectorAll('.tabular-nums')).toHaveLength(4)
    expect(container.querySelectorAll('h1')).toHaveLength(0)
  })
})
