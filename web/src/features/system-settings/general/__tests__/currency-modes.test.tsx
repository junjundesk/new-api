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
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { PricingSection } from '../pricing-section'

const i18n = createInstance()
await i18n.init({ lng: 'en', resources: { en: { translation: {} } } })
let actions: HTMLDivElement
let client: QueryClient
function renderCurrencySettings() {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  actions = document.createElement('div')
  document.body.append(actions)
  const routeTree = createRootRoute({
    component: () => (
      <SettingsPageProvider actionsContainer={actions}>
        <PricingSection
          defaultValues={{
            QuotaPerUnit: 500000,
            USDExchangeRate: 7,
            DisplayTokenStatEnabled: true,
            general_setting: {
              quota_display_type: 'CNY',
              custom_currency_symbol: 'HK$',
              custom_currency_exchange_rate: 8,
              model_price_display_type: 'USD',
              model_price_custom_symbol: '¤',
              model_price_custom_exchange_rate: 1,
            },
          }}
        />
      </SettingsPageProvider>
    ),
  })
  const router = createRouter({
    routeTree,
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <RouterProvider router={router} />
      </I18nextProvider>
    </QueryClientProvider>
  )
  return userEvent.setup()
}
afterEach(() => {
  cleanup()
  actions.remove()
  client.clear()
  vi.restoreAllMocks()
})

it('saves a new balance currency without writing the model currency', async () => {
  const update = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const user = renderCurrencySettings()
  const balance = await screen.findByRole('combobox', {
    name: 'Account balance currency',
  })
  expect(balance).toHaveTextContent('CNY')
  await user.click(balance)
  await user.click(await screen.findByRole('option', { name: 'USD' }))
  expect(
    screen.getByRole('combobox', { name: 'Model price currency' })
  ).toHaveTextContent('USD')
  await user.click(screen.getByRole('button', { name: 'Save Changes' }))
  await waitFor(() =>
    expect(update.mock.calls).toEqual([
      [
        '/api/option/',
        { key: 'general_setting.quota_display_type', value: 'USD' },
      ],
    ])
  )
})

it('discards unfinished custom settings when switching back to a standard currency', async () => {
  const update = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const user = renderCurrencySettings()
  const prices = await screen.findByRole('combobox', {
    name: 'Model price currency',
  })
  await user.click(prices)
  await user.click(
    await screen.findByRole('option', { name: 'Custom Currency' })
  )
  await user.clear(screen.getByLabelText('Units per USD'))
  await user.click(prices)
  await user.click(await screen.findByRole('option', { name: 'CNY' }))
  await user.click(screen.getByRole('button', { name: 'Save Changes' }))
  await waitFor(() =>
    expect(update.mock.calls).toEqual([
      [
        '/api/option/',
        { key: 'general_setting.model_price_display_type', value: 'CNY' },
      ],
    ])
  )
})

it('keeps a rejected currency change editable so it can be retried', async () => {
  const update = vi
    .spyOn(api, 'put')
    .mockResolvedValueOnce({
      data: { success: false, message: 'Write failed' },
    })
    .mockResolvedValueOnce({ data: { success: true } })
  const user = renderCurrencySettings()
  await user.click(
    await screen.findByRole('combobox', { name: 'Model price currency' })
  )
  await user.click(await screen.findByRole('option', { name: 'CNY' }))
  await user.click(screen.getByRole('button', { name: 'Save Changes' }))
  const retry = await screen.findByRole('button', { name: 'Save Changes' })
  await user.click(retry)
  await waitFor(() => expect(update).toHaveBeenCalledTimes(2))
  expect(update.mock.calls[1]).toEqual([
    '/api/option/',
    { key: 'general_setting.model_price_display_type', value: 'CNY' },
  ])
})

it('validates and saves a custom model currency without changing the balance settings', async () => {
  const update = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const user = renderCurrencySettings()
  const prices = await screen.findByRole('combobox', {
    name: 'Model price currency',
  })
  await user.click(prices)
  expect(
    screen.queryByRole('option', { name: 'Tokens Only' })
  ).not.toBeInTheDocument()
  await user.click(
    await screen.findByRole('option', { name: 'Custom Currency' })
  )
  const symbol = screen.getByLabelText('Custom Currency Symbol')
  await user.clear(symbol)
  const save = screen.getByRole('button', { name: 'Save Changes' })
  await user.click(save)
  expect(
    await screen.findByText('Custom currency symbol is required')
  ).toBeVisible()
  expect(update).not.toHaveBeenCalled()
  await user.type(symbol, '€')
  const rate = screen.getByLabelText('Units per USD')
  await user.clear(rate)
  await user.type(rate, '0.9')
  await user.click(save)
  await waitFor(() => expect(update).toHaveBeenCalledTimes(3))
  expect(update.mock.calls).toEqual(
    expect.arrayContaining([
      [
        '/api/option/',
        { key: 'general_setting.model_price_display_type', value: 'CUSTOM' },
      ],
      [
        '/api/option/',
        { key: 'general_setting.model_price_custom_symbol', value: '€' },
      ],
      [
        '/api/option/',
        {
          key: 'general_setting.model_price_custom_exchange_rate',
          value: '0.9',
        },
      ],
    ])
  )
  expect(
    screen.getByRole('combobox', { name: 'Account balance currency' })
  ).toHaveTextContent('CNY')
})
