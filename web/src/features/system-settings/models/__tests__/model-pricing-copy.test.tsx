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
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { initReactI18next } from 'react-i18next'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { RatioSettingsCard } from '../ratio-settings-card'

await i18next
  .use(initReactI18next)
  .init({ lng: 'en', resources: { en: { translation: {} } } })

const emptyPrices = {
  ModelPrice: '{}',
  ModelRatio: '{}',
  CacheRatio: '{}',
  CreateCacheRatio: '{}',
  CompletionRatio: '{}',
  ImageRatio: '{}',
  AudioRatio: '{}',
  AudioCompletionRatio: '{}',
  BillingMode: '{}',
  BillingExpr: '{}',
  ExposeRatioEnabled: false,
}

function renderPricing(
  prices: Partial<typeof emptyPrices>,
  tab: 'models' | 'unset-models' = 'unset-models'
) {
  const user = userEvent.setup()
  const writes: Record<string, Record<string, unknown>> = {}
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: ['gpt-5.6'] },
  })
  vi.spyOn(api, 'put').mockImplementation(async (_url, option) => {
    const { key, value } = option as { key: string; value: string }
    writes[key] = JSON.parse(value)
    return { data: { success: true } }
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <RatioSettingsCard
        visibleTabs={[tab]}
        modelDefaults={{ ...emptyPrices, ...prices }}
        groupDefaults={{
          GroupRatio: '{}',
          TopupGroupRatio: '{}',
          UserUsableGroups: '{}',
          GroupGroupRatio: '{}',
          AutoGroups: '[]',
          MaxTokenAutoGroups: 1,
          DefaultUseAutoGroup: false,
          GroupSpecialUsableGroup: '{}',
          GroupModelDescriptions: '{}',
        }}
        toolPricesDefault='{}'
      />
    </QueryClientProvider>
  )
  return { user, writes }
}

async function openSourcePicker(user: ReturnType<typeof userEvent.setup>) {
  const trigger = screen.getByRole('combobox', {
    name: 'Copy pricing from model',
  })
  await user.click(trigger)
  expect(trigger).toHaveAttribute('aria-expanded', 'true')
  return screen.findByLabelText('Search models', { selector: 'input' })
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('copy saved pricing to a model', () => {
  it('lets an unset target copy all token prices, including zero, from outside its table without writing until saved', async () => {
    const { user, writes } = renderPricing({
      ModelRatio: '{"gpt-5.5":2.5,"other":1}',
      CompletionRatio: '{"gpt-5.5":6}',
      CacheRatio: '{"gpt-5.5":0,"cache-only":0.2}',
      CreateCacheRatio: '{"gpt-5.5":1.25}',
      ImageRatio: '{"gpt-5.5":2}',
      AudioRatio: '{"gpt-5.5":4}',
      AudioCompletionRatio: '{"gpt-5.5":3}',
      BillingMode: '{"empty-expression":"tiered_expr"}',
    })
    await user.click(await screen.findByRole('cell', { name: 'gpt-5.6' }))
    expect(
      screen.queryByRole('cell', { name: 'gpt-5.5' })
    ).not.toBeInTheDocument()

    const search = await openSourcePicker(user)
    expect(
      screen.queryByRole('option', {
        name: /cache-only|empty-expression|gpt-5.6/,
      })
    ).not.toBeInTheDocument()
    await user.type(search, '5.5')
    expect(
      await screen.findByRole('option', { name: /gpt-5.5.*Per-token.*Input/ })
    ).toBeVisible()
    expect(
      screen.queryByRole('option', { name: /other/ })
    ).not.toBeInTheDocument()
    await user.keyboard('{Enter}')

    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(screen.getByRole('textbox', { name: 'Model name' })).toHaveValue(
      'gpt-5.6'
    )
    expect(screen.getByPlaceholderText('3')).toHaveValue('5')
    expect(screen.getByDisplayValue('0')).toBeEnabled()
    expect(writes).toEqual({})
    await user.click(screen.getByRole('button', { name: 'Save model prices' }))
    await screen.findByText('No models with unset prices')
    expect(writes).toEqual({
      ModelRatio: { 'gpt-5.5': 2.5, other: 1, 'gpt-5.6': 2.5 },
      CompletionRatio: { 'gpt-5.5': 6, 'gpt-5.6': 6 },
      CacheRatio: { 'gpt-5.5': 0, 'cache-only': 0.2, 'gpt-5.6': 0 },
      CreateCacheRatio: { 'gpt-5.5': 1.25, 'gpt-5.6': 1.25 },
      ImageRatio: { 'gpt-5.5': 2, 'gpt-5.6': 2 },
      AudioRatio: { 'gpt-5.5': 4, 'gpt-5.6': 4 },
      AudioCompletionRatio: { 'gpt-5.5': 3, 'gpt-5.6': 3 },
    })
  })

  it('requires confirmation to replace an expression with a free fixed price and removes only the target’s old settings', async () => {
    const { user, writes } = renderPricing(
      {
        ModelPrice: '{"free":0}',
        ModelRatio: '{"free":7,"target":3}',
        CacheRatio: '{"target":0.1,"other":0.5}',
        BillingMode: '{"target":"tiered_expr"}',
        BillingExpr: '{"target":"p * 2"}',
      },
      'models'
    )
    await user.click(await screen.findByRole('cell', { name: /target/ }))
    await openSourcePicker(user)
    expect(
      screen.queryByRole('option', { name: /target/ })
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole('option', { name: /free.*Per-request/ }))
    const confirm = await screen.findByRole('alertdialog', {
      name: 'Replace model pricing?',
    })
    expect(confirm).toHaveAccessibleDescription(/target.*free/)
    await user.click(within(confirm).getByRole('button', { name: 'Replace' }))
    expect(screen.getByRole('tab', { name: 'Per-request' })).toHaveAttribute(
      'aria-selected',
      'true'
    )
    expect(screen.getByPlaceholderText('0.01')).toHaveValue('0')
    expect(writes).toEqual({})
    await user.click(screen.getByRole('button', { name: 'Save model prices' }))
    await waitFor(() =>
      expect(writes).toEqual({
        ModelPrice: { free: 0, target: 0 },
        ModelRatio: { free: 7 },
        CacheRatio: { other: 0.5 },
        'billing_setting.billing_mode': {},
        'billing_setting.billing_expr': {},
      })
    )
  })

  it('leaves a manual draft intact when the administrator cancels copying into an unset target', async () => {
    const { user, writes } = renderPricing({ ModelRatio: '{"gpt-5.5":2.5}' })
    await user.click(await screen.findByRole('cell', { name: 'gpt-5.6' }))
    await user.type(screen.getByPlaceholderText('3'), '9')
    await openSourcePicker(user)
    await user.click(screen.getByRole('option', { name: /gpt-5.5/ }))
    const confirm = await screen.findByRole('alertdialog')
    await user.click(within(confirm).getByRole('button', { name: 'Cancel' }))
    expect(screen.getByPlaceholderText('3')).toHaveValue('9')
    expect(writes).toEqual({})
  })

  it.each([
    [
      'canonical request rules',
      '(tier("base", p * 5 + c * 30)) * (header("priority") == "yes" ? 2 : 1)',
    ],
    [
      'an explicit zero-priced cache lane',
      'tier("base", p * 5 + c * 30 + cr * 0)',
    ],
    [
      'a versioned expression with a zero-priced cache lane',
      'v1:(tier("base", p * 5 + c * 30 + cr * 0)) * (header("priority") == "yes" ? 2 : 1)',
    ],
  ])(
    'copies %s and fallback pricing without rewriting the expression',
    async (_description, expr) => {
      const { user, writes } = renderPricing({
        BillingMode: '{"gpt-5.5":"tiered_expr"}',
        BillingExpr: JSON.stringify({ 'gpt-5.5': expr }),
        ModelPrice: '{"gpt-5.5":0}',
        ModelRatio: '{"gpt-5.5":2.5}',
        CacheRatio: '{"gpt-5.6":0.1}',
      })
      await user.click(await screen.findByRole('cell', { name: 'gpt-5.6' }))
      await openSourcePicker(user)
      await user.click(
        screen.getByRole('option', { name: /gpt-5.5.*Expression/ })
      )
      // The target is unset but has a partial cache ratio that would be overwritten.
      await user.click(
        within(await screen.findByRole('alertdialog')).getByRole('button', {
          name: 'Replace',
        })
      )
      expect(screen.getByRole('tab', { name: 'Expression' })).toHaveAttribute(
        'aria-selected',
        'true'
      )
      expect(screen.getByText(expr, { selector: 'span' })).toBeVisible()
      await user.click(
        screen.getByRole('button', { name: 'Save model prices' })
      )
      await screen.findByText('No models with unset prices')
      expect(writes).toEqual({
        'billing_setting.billing_mode': {
          'gpt-5.5': 'tiered_expr',
          'gpt-5.6': 'tiered_expr',
        },
        'billing_setting.billing_expr': { 'gpt-5.5': expr, 'gpt-5.6': expr },
        ModelPrice: { 'gpt-5.5': 0, 'gpt-5.6': 0 },
        ModelRatio: { 'gpt-5.5': 2.5, 'gpt-5.6': 2.5 },
        CacheRatio: {},
      })
    }
  )

  it('allows a new model name to use a template without treating the name as an existing pricing draft', async () => {
    const { user, writes } = renderPricing(
      { ModelRatio: '{"gpt-5.5":2.5}' },
      'models'
    )
    await user.click(screen.getAllByRole('button', { name: 'Add model' })[0])
    expect(
      screen.getByRole('combobox', { name: 'Copy pricing from model' })
    ).toBeDisabled()
    await user.type(
      screen.getByRole('textbox', { name: 'Model name' }),
      'future-model'
    )
    await openSourcePicker(user)
    await user.click(screen.getByRole('option', { name: /gpt-5.5/ }))
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(writes).toEqual({})
    await user.click(screen.getByRole('button', { name: 'Save model prices' }))
    expect(
      await screen.findByRole('cell', { name: 'future-model' })
    ).toBeVisible()
    expect(writes.ModelRatio).toEqual({ 'gpt-5.5': 2.5, 'future-model': 2.5 })
  })

  it('shows an empty picker without altering the target if no other model has saved pricing', async () => {
    const { user, writes } = renderPricing(
      { ModelRatio: '{"only-model":2.5}' },
      'models'
    )
    await user.click(await screen.findByRole('cell', { name: 'only-model' }))
    await openSourcePicker(user)
    expect(await screen.findByText('No priced models found')).toBeVisible()
    expect(screen.queryByRole('option')).not.toBeInTheDocument()
    await user.keyboard('{Escape}')
    expect(
      screen.getByRole('combobox', { name: 'Copy pricing from model' })
    ).toHaveAttribute('aria-expanded', 'false')
    expect(writes).toEqual({})
  })

  it('keeps a saved copy independent when the source price changes later', async () => {
    const { user, writes } = renderPricing(
      { ModelPrice: '{"old":0.1,"new":0.2}' },
      'models'
    )
    await user.click(await screen.findByRole('cell', { name: 'new' }))
    await openSourcePicker(user)
    await user.click(screen.getByRole('option', { name: /old/ }))
    await user.click(
      within(await screen.findByRole('alertdialog')).getByRole('button', {
        name: 'Replace',
      })
    )
    await user.click(screen.getByRole('button', { name: 'Save model prices' }))
    await waitFor(() =>
      expect(writes.ModelPrice).toEqual({ old: 0.1, new: 0.1 })
    )

    await user.click(screen.getByRole('cell', { name: 'old' }))
    const price = screen.getByPlaceholderText('0.01')
    await user.clear(price)
    await user.type(price, '0.4')
    await user.click(screen.getByRole('button', { name: 'Save model prices' }))
    await waitFor(() =>
      expect(writes.ModelPrice).toEqual({ old: 0.4, new: 0.1 })
    )
  })

  it('lets a mobile user adjust the copied price in the sheet without changing the source', async () => {
    const matchMedia = window.matchMedia.bind(window)
    vi.spyOn(window, 'matchMedia').mockImplementation((query) =>
      query === '(max-width: 767px)'
        ? matchMedia('(min-width: 0px)')
        : matchMedia(query)
    )
    const { user, writes } = renderPricing({ ModelPrice: '{"gpt-5.5":0.1}' })
    await user.click(await screen.findByRole('cell', { name: 'gpt-5.6' }))
    const sheet = await screen.findByRole('dialog', {
      name: 'Edit model pricing',
    })
    await openSourcePicker(user)
    await user.click(screen.getByRole('option', { name: /gpt-5.5/ }))
    const price = within(sheet).getByPlaceholderText('0.01')
    expect(price).toHaveValue('0.1')
    await user.clear(price)
    await user.type(price, '0.3')
    await user.click(
      within(sheet).getByRole('button', { name: 'Save model prices' })
    )
    await waitFor(() =>
      expect(writes.ModelPrice).toEqual({ 'gpt-5.5': 0.1, 'gpt-5.6': 0.3 })
    )
  })
})
