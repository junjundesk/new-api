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
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, expect, it, vi } from 'vitest'

import en from '@/i18n/locales/en.json'
import zhCN from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { channelSchema } from '../../types'
import { ChannelsProvider } from '../channels-provider'
import { ChannelMutateDrawer } from '../drawers/channel-mutate-drawer'

let client: QueryClient

afterEach(() => {
  cleanup()
  client?.clear()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

it('shows the saved reasoning level, lets an admin select max, and saves the override', async () => {
  const user = userEvent.setup()
  const i18n = createInstance()
  await i18n.init({
    lng: 'en',
    resources: { en, zhCN },
    nsSeparator: false,
  })
  const summary = channelSchema.parse({
    id: 7,
    name: 'Upstream',
    type: 1,
    key: '',
    models: 'model-a',
    status: 1,
    base_url: 'https://primary.example',
    created_time: 0,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/channel/7') {
      return {
        data: {
          success: true,
          data: { ...summary, setting: '{"reasoning_effort":"medium"}' },
        },
      }
    }
    return {
      data: { success: true, data: url === '/api/group/' ? ['default'] : [] },
    }
  })
  const put = vi.spyOn(api, 'put').mockResolvedValue({
    data: { success: true },
  })
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'editor',
    role: ROLE.ADMIN,
    permissions: {
      admin_permissions: {
        channel: { write: true, sensitive_write: true },
      },
    },
  })
  client = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: 0 } },
  })
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <ChannelsProvider>
          <ChannelMutateDrawer
            open
            currentRow={summary}
            onOpenChange={() => {}}
          />
        </ChannelsProvider>
      </QueryClientProvider>
    </I18nextProvider>
  )

  await screen.findByDisplayValue('Upstream')
  const effortSelect = await screen.findByRole('combobox', {
    name: 'Force Reasoning Effort',
  })
  expect(effortSelect).toHaveTextContent('Medium')

  await user.click(effortSelect)
  await user.click(await screen.findByRole('option', { name: 'Max' }))
  expect(effortSelect).toHaveTextContent('Max')

  await user.click(screen.getByRole('button', { name: 'Update Channel' }))
  await waitFor(() => expect(put).toHaveBeenCalled())
  const payload = put.mock.calls[0]?.[1] as { setting?: string }
  expect(JSON.parse(payload.setting || '{}').reasoning_effort).toBe('max')
})
