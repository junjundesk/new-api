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

import { channelSchema, type Channel } from '../../types'
import { ChannelsProvider } from '../channels-provider'
import { ChannelMutateDrawer } from '../drawers/channel-mutate-drawer'

let client: QueryClient

async function editChannel(
  details: Partial<Channel>,
  sensitiveWrite = true,
  language = 'en'
) {
  const user = userEvent.setup()
  const i18n = createInstance()
  await i18n.init({
    lng: language,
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
      return { data: { success: true, data: { ...summary, ...details } } }
    }
    const data = url === '/api/group/' ? ['default'] : []
    return { data: { success: true, data } }
  })
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'editor',
    role: ROLE.ADMIN,
    permissions: {
      admin_permissions: {
        channel: { write: true, sensitive_write: sensitiveWrite },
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
  return { user, put }
}

afterEach(() => {
  cleanup()
  client?.clear()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

it('enabling a previously disabled fallback by keyboard requires a URL and a masked credential', async () => {
  const { user, put } = await editChannel({ fallback_enabled: false })
  const toggle = screen.getByRole('switch', { name: 'Use a fallback endpoint' })
  expect(toggle).not.toBeChecked()
  expect(screen.queryByLabelText('Fallback credential')).not.toBeInTheDocument()
  toggle.focus()
  await user.keyboard(' ')
  expect(toggle).toBeChecked()
  const url = screen.getByRole('textbox', { name: 'Fallback base URL' })
  const key = screen.getByLabelText('Fallback credential')
  expect(key).toHaveAttribute('type', 'password')
  expect(key).toHaveAttribute('autocomplete', 'new-password')
  const save = screen.getByRole('button', { name: 'Update Channel' })
  await user.click(save)
  expect(await screen.findByText('Enter a fallback credential')).toBeVisible()
  expect(key).toHaveAttribute('aria-invalid', 'true')
  expect(url).toHaveAttribute('aria-invalid', 'true')
  expect(put).not.toHaveBeenCalled()
  await user.type(url, 'https://fallback.example')
  await user.type(key, 'fallback-test-key')
  await user.click(save)
  await waitFor(() => expect(put).toHaveBeenCalled())
  expect(put.mock.calls[0][1]).toMatchObject({
    id: 7,
    base_url: 'https://primary.example',
    fallback_enabled: true,
    fallback_base_url: 'https://fallback.example',
    fallback_key: 'fallback-test-key',
  })
  expect(put.mock.calls[0][1]).not.toHaveProperty('key')
})

it('turning off a saved fallback warns about removal and sends no credential, even if a replacement was drafted', async () => {
  const { user, put } = await editChannel({
    type: 57,
    fallback_enabled: true,
    fallback_base_url: 'https://saved.example',
  })
  const key = screen.getByRole('textbox', { name: 'Fallback credential' })
  expect(key).toHaveValue('')
  expect(key).not.toBeRequired()
  await user.click(key)
  await user.paste('{\n  "account_id": "a",\n  "access_token": "test"\n}')
  await user.click(
    screen.getByRole('switch', { name: 'Use a fallback endpoint' })
  )
  expect(screen.queryByLabelText('Fallback credential')).not.toBeInTheDocument()
  expect(
    screen.getByText(
      'Saving with fallback off removes its URL, credential, and model mappings.'
    )
  ).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Update Channel' }))
  await waitFor(() => expect(put).toHaveBeenCalled())
  expect(put.mock.calls[0][1]).toHaveProperty('fallback_enabled', false)
  expect(put.mock.calls[0][1]).not.toHaveProperty('fallback_key')
  expect(put.mock.calls[0][1]).not.toHaveProperty('fallback_base_url')
})

it('locks fallback controls without sensitive-write permission but allows an unrelated edit without sending fallback data', async () => {
  const { user, put } = await editChannel(
    {
      fallback_enabled: true,
      fallback_base_url: 'https://saved.example',
      fallback_model_mapping: '{"model-a":"endpoint-only"}',
    },
    false
  )
  expect(
    screen.getByRole('switch', { name: 'Use a fallback endpoint' })
  ).toBeDisabled()
  expect(
    screen.getByRole('textbox', { name: 'Fallback base URL' })
  ).toBeDisabled()
  expect(screen.getByLabelText('Fallback credential')).toBeDisabled()
  expect(
    await screen.findByRole('textbox', { name: 'Fallback endpoint model' })
  ).toBeDisabled()
  await user.type(screen.getByRole('textbox', { name: 'Name *' }), ' renamed')
  await user.click(screen.getByRole('button', { name: 'Update Channel' }))
  await waitFor(() => expect(put).toHaveBeenCalled())
  expect(put.mock.calls[0][1]).toHaveProperty('name', 'Upstream renamed')
  expect(put.mock.calls[0][1]).not.toHaveProperty('fallback_enabled')
  expect(put.mock.calls[0][1]).not.toHaveProperty('fallback_base_url')
  expect(put.mock.calls[0][1]).not.toHaveProperty('fallback_key')
})

it('adds a model only on the fallback endpoint without rewriting primary candidates', async () => {
  const primary = '{"model-a":["primary-id","backup-id"]}'
  const { user, put } = await editChannel({
    model_mapping: primary,
    fallback_enabled: true,
    fallback_base_url: 'https://saved.example',
  })
  const add = await screen.findByRole('button', {
    name: 'Add fallback endpoint model',
  })
  add.focus()
  await user.keyboard('{Enter}')
  await user.type(
    screen.getByRole('textbox', { name: 'Fallback endpoint model' }),
    'endpoint-id'
  )
  expect(
    screen.queryByRole('button', { name: 'Add fallback endpoint model' })
  ).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Update Channel' }))
  await waitFor(() => expect(put).toHaveBeenCalled())
  expect(put.mock.calls[0][1]).toMatchObject({
    model_mapping: primary,
    fallback_model_mapping: '{"model-a":"endpoint-id"}',
  })
})

it('removes the last endpoint-only mapping without creating a primary mapping', async () => {
  const { user, put } = await editChannel({
    fallback_enabled: true,
    fallback_base_url: 'https://saved.example',
    fallback_model_mapping: '{"model-a":"endpoint-id"}',
  })
  expect(
    await screen.findByRole('textbox', { name: 'Fallback endpoint model' })
  ).toHaveValue('endpoint-id')
  expect(screen.getByLabelText('Replacement Model')).toHaveValue('')
  await user.click(
    screen.getByRole('button', { name: 'Remove fallback endpoint model' })
  )
  await user.click(screen.getByRole('button', { name: 'Update Channel' }))
  await waitFor(() => expect(put).toHaveBeenCalled())
  expect(put.mock.calls[0][1]).toMatchObject({
    model_mapping: '',
    fallback_model_mapping: '{}',
  })
})

it('exposes the Chinese operator labels for the switch, endpoint and credential', async () => {
  await editChannel(
    { fallback_enabled: true, fallback_base_url: 'https://saved.example' },
    true,
    'zhCN'
  )
  expect(screen.getByRole('switch', { name: '启用渠道兜底' })).toBeChecked()
  expect(screen.getByRole('textbox', { name: '兜底 API 地址' })).toHaveValue(
    'https://saved.example'
  )
  expect(screen.getByLabelText('兜底密钥')).toHaveValue('')
})

it('does not offer fallback on the proprietary Xunfei WebSocket channel', async () => {
  await editChannel({ type: 18, other: 'v2.1' })
  expect(
    screen.getByRole('switch', { name: 'Use a fallback endpoint' })
  ).toBeDisabled()
  expect(screen.queryByLabelText('Fallback credential')).not.toBeInTheDocument()
})
