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
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { PublicHeader } from '../components/public-header'

// Header chrome pulls in dialogs, popovers and system hooks that render heavy
// trees unrelated to the nav material behavior under test.
vi.mock('@/components/dialog', () => ({ Dialog: () => null }))
vi.mock('@/components/notice-dialog', () => ({ NoticeDialog: () => null }))
vi.mock('@/components/notification-popover', () => ({
  NotificationPopover: () => null,
}))
vi.mock('@/components/profile-dropdown', () => ({
  ProfileDropdown: () => null,
}))
vi.mock('@/components/theme-switch', () => ({ ThemeSwitch: () => null }))
vi.mock('@/components/language-switcher', () => ({
  LanguageSwitcher: () => null,
}))
vi.mock('@/hooks/use-top-nav-links', () => ({ useTopNavLinks: () => [] }))
vi.mock('@/hooks/use-notifications', () => ({
  useNotifications: () => ({
    notice: '',
    announcements: [],
    unreadCount: 0,
    unreadNoticeCount: 0,
    loading: false,
    popoverOpen: false,
    setPopoverOpen: () => {},
    activeTab: 'all',
    setActiveTab: () => {},
    markNoticeAsRead: () => {},
  }),
}))

const i18n = createInstance()
await i18n.init({
  lng: 'en',
  resources: { en: { translation: {} } },
  interpolation: { escapeValue: false },
})

const clients: QueryClient[] = []
const scrollHandlers = new Set<() => void>()

function installScrollHarness(scrollY: number) {
  Object.defineProperty(window, 'scrollY', {
    configurable: true,
    value: scrollY,
    writable: true,
  })
  const add = window.addEventListener
  const remove = window.removeEventListener
  vi.spyOn(window, 'addEventListener').mockImplementation((type, handler) => {
    if (type === 'scroll' && typeof handler === 'function') {
      scrollHandlers.add(handler as () => void)
    }
    return add.call(window, type as string, handler as EventListener)
  })
  vi.spyOn(window, 'removeEventListener').mockImplementation(
    (type, handler) => {
      if (type === 'scroll' && typeof handler === 'function') {
        scrollHandlers.delete(handler as () => void)
      }
      return remove.call(window, type as string, handler as EventListener)
    }
  )
}

function triggerScroll(scrollY: number) {
  Object.defineProperty(window, 'scrollY', {
    configurable: true,
    value: scrollY,
    writable: true,
  })
  act(() => {
    for (const handler of scrollHandlers) handler()
  })
}

async function renderHeader() {
  const client = new QueryClient({
    defaultOptions: { queries: { enabled: false, retry: false } },
  })
  clients.push(client)

  const root = createRootRoute({ component: Outlet })
  const routes = ['/', '/sign-in', '/pricing', '/docs'].map((path) =>
    createRoute({
      getParentRoute: () => root,
      path: path as '/',
      component: () => <PublicHeader />,
    })
  )
  const router = createRouter({
    routeTree: root.addChildren(routes),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })

  render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <RouterProvider router={router} />
      </I18nextProvider>
    </QueryClientProvider>
  )
  await act(async () => {
    await router.load()
  })
}

beforeEach(() => {
  scrollHandlers.clear()
  installScrollHarness(0)
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  for (const client of clients.splice(0)) client.clear()
})

describe('PublicHeader marketing material', () => {
  it('starts transparent instead of frosted at the top of the page', async () => {
    await renderHeader()

    const bar = screen.getByRole('banner')
    expect(bar).toBeInTheDocument()
    // The nav shell is the child that swaps its background on scroll.
    const shell = bar.firstElementChild as HTMLElement
    expect(shell.className).toContain('bg-transparent')
    expect(shell.className).not.toContain('marketing-nav-bg')
  })

  it('switches to the frosted marketing material once scrolled', async () => {
    await renderHeader()
    const bar = screen.getByRole('banner')
    const shell = bar.firstElementChild as HTMLElement

    triggerScroll(80)

    // Apple global-nav behavior: a hairline plus the tokenized frosted
    // background, driven by --marketing-nav-bg rather than bg-background/60.
    expect(shell.className).toContain('backdrop-blur-[var(--marketing-blur)]')
    expect(shell.className).toContain('bg-[var(--marketing-nav-bg)]')
    expect(shell.className).toContain('border-[var(--marketing-hairline)]')
    expect(shell.className).not.toContain('bg-background/60')
  })

  it('keeps full width instead of collapsing into a floating pill', async () => {
    await renderHeader()
    const shell = screen.getByRole('banner').firstElementChild as HTMLElement

    triggerScroll(80)

    // Width stability is the point of the change: the previous implementation
    // animated the bar into a narrow capsule, which fought the centered hero.
    expect(shell.className).not.toContain('max-w-[52rem]')
    expect(shell.className).not.toContain('rounded-2xl')
    const nav = shell.firstElementChild as HTMLElement
    expect(nav).toHaveClass('marketing-shell')
  })
})
