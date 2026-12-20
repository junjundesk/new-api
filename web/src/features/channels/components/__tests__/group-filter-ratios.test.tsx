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
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, describe, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { Route as ChannelsRoute } from '@/routes/_authenticated/channels/index'

import { ChannelsProvider } from '../channels-provider'
import { ChannelsTable } from '../channels-table'

const clients: QueryClient[] = []

function mockChannelsGroups() {
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/group/') {
      return {
        data: {
          success: true,
          data: ['default', 'vip', 'auto', 'trial', 'partner'],
          ratios: { default: 1, vip: 0.3, trial: 0.03, partner: 0.3 },
        },
      }
    }
    return {
      data: { success: true, data: { items: [], total: 0, type_counts: {} } },
    }
  })
}

async function renderChannelsTable() {
  const i18n = createInstance()
  await i18n.init({
    lng: 'en',
    resources: { en: { translation: {} } },
    interpolation: { escapeValue: false },
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: 0 } },
  })
  clients.push(client)

  const rootRoute = createRootRoute({ component: Outlet })
  const authenticatedRoute = createRoute({
    getParentRoute: () => rootRoute,
    id: '_authenticated',
    component: Outlet,
  })
  const channelsRoute = createRoute({
    getParentRoute: () => authenticatedRoute,
    path: 'channels/',
    validateSearch: ChannelsRoute.options.validateSearch,
    component: () => (
      <ChannelsProvider>
        <ChannelsTable />
      </ChannelsProvider>
    ),
  })
  const router = createRouter({
    routeTree: rootRoute.addChildren([
      authenticatedRoute.addChildren([channelsRoute]),
    ]),
    history: createMemoryHistory({ initialEntries: ['/channels'] }),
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
  return router
}

afterEach(() => {
  cleanup()
  for (const client of clients.splice(0)) client.clear()
  vi.restoreAllMocks()
})

describe('channels group filter ratios', () => {
  test('shows each group ratio while keeping the bare group as the filter value', async () => {
    mockChannelsGroups()
    const router = await renderChannelsTable()
    const user = userEvent.setup()

    await user.click(await screen.findByRole('button', { name: /^Group\b/ }))

    expect(
      await screen.findByRole('option', { name: 'default · 1x' })
    ).toBeVisible()
    expect(screen.getByRole('option', { name: 'vip · 0.3x' })).toBeVisible()
    expect(screen.getByRole('option', { name: 'auto' })).toBeVisible()

    await user.click(screen.getByRole('option', { name: 'vip · 0.3x' }))

    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({
        group: ['vip'],
      })
    )
  })

  test('filters groups when the group ratio is entered in the search box', async () => {
    mockChannelsGroups()
    await renderChannelsTable()
    const user = userEvent.setup()

    await user.click(await screen.findByRole('button', { name: /^Group\b/ }))
    await user.type(await screen.findByRole('combobox'), '0.3')

    expect(
      await screen.findByRole('option', { name: 'vip · 0.3x' })
    ).toBeVisible()
    expect(screen.getByRole('option', { name: 'partner · 0.3x' })).toBeVisible()
    expect(screen.getAllByRole('option')).toHaveLength(2)
  })

  test('hiding sensitive data excludes the hidden group names from search', async () => {
    mockChannelsGroups()
    await renderChannelsTable()
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: 'Hide' }))
    await user.click(screen.getByRole('button', { name: /^Group\b/ }))
    await screen.findAllByRole('option', { name: '••••' })
    await user.type(screen.getByRole('combobox'), 'vip')
    expect(screen.queryByRole('option')).not.toBeInTheDocument()
  })
})
