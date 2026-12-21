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
import { act, cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { ChannelAccess } from '..'

const i18n = createInstance()
await i18n.init({ lng: 'en', resources: { en: { translation: {} } } })
afterEach(() => {
  cleanup()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

async function renderAccess(canReveal = true) {
  const key = {
    can_reveal: canReveal,
    id: 18,
    name: 'Partner A',
    username: 'issuer',
    channel_id: 7,
    channel_name: 'Private',
    status: 1,
    created_time: 100,
    allow_disabled: true,
  }
  vi.spyOn(api, 'get').mockImplementation(async () => ({
    data: { success: true, data: { items: [{ ...key }], total: 1 } },
  }))
  const revoke = vi.spyOn(api, 'delete').mockImplementation(async () => {
    key.status = 2
    return { data: { success: true } }
  })
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'issuer', role: ROLE.SUPER_ADMIN })
  const root = createRootRoute({ component: Outlet })
  const authenticated = createRoute({
    getParentRoute: () => root,
    id: '_authenticated',
    component: Outlet,
  })
  const access = createRoute({
    getParentRoute: () => authenticated,
    path: 'channel-access',
    component: ChannelAccess,
  })
  const logs = createRoute({
    getParentRoute: () => authenticated,
    path: 'usage-logs/$section',
    component: () => <h1>Logs</h1>,
  })
  const router = createRouter({
    routeTree: root.addChildren([authenticated.addChildren([access, logs])]),
    history: createMemoryHistory({ initialEntries: ['/channel-access'] }),
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: 0 } },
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
  return { router, revoke, user: userEvent.setup() }
}

it('reveals the selected key on demand, copies it automatically, and clears it on close', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: { key: 'sk-ext-example' } },
  })
  const { user } = await renderAccess()
  const reveal = await screen.findByRole('button', { name: 'Reveal key' })
  expect(post).not.toHaveBeenCalled()
  await user.click(reveal)
  expect(post.mock.calls[0][0]).toBe('/api/channel/external-keys/18/reveal')
  const input = await screen.findByLabelText('External key')
  expect(input).toHaveAttribute('type', 'text')
  expect(input).toHaveValue('sk-ext-example')
  expect(await navigator.clipboard.readText()).toBe('sk-ext-example')
  await user.click(screen.getByRole('button', { name: 'Hide' }))
  expect(input).toHaveAttribute('type', 'password')
  await user.click(screen.getByRole('button', { name: 'Copy Key' }))
  expect(await navigator.clipboard.readText()).toBe('sk-ext-example')
  await user.keyboard('{Escape}')
  expect(screen.queryByDisplayValue('sk-ext-example')).not.toBeInTheDocument()
})

it('does not offer to reveal an unrecoverable key', async () => {
  await renderAccess(false)
  expect(await screen.findByText('Partner A', { exact: false })).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Reveal key' })
  ).not.toBeInTheDocument()
})

it('requires confirmation to revoke a key and keeps the link to its historical logs', async () => {
  const { router, revoke, user } = await renderAccess()
  await user.click(await screen.findByRole('button', { name: 'Revoke' }))
  const dialog = await screen.findByRole('alertdialog', {
    name: 'Revoke external key?',
  })
  expect(revoke).not.toHaveBeenCalled()
  await user.click(within(dialog).getByRole('button', { name: 'Revoke' }))
  expect(await screen.findByText('Revoked')).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Reveal key' })
  ).not.toBeInTheDocument()
  expect(revoke).toHaveBeenCalledWith('/api/channel/external-keys/18')
  await user.click(screen.getByText('View logs'))
  expect(await screen.findByRole('heading', { name: 'Logs' })).toBeVisible()
  expect(router.state.location.pathname).toBe('/usage-logs/external')
  expect(router.state.location.search).toEqual({ externalKeyId: 18 })
})
