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
  fireEvent,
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

import { SettingsPageProvider } from '../../components/settings-page-context'
import { RatioSettingsCard } from '../ratio-settings-card'

await i18next
  .use(initReactI18next)
  .init({ lng: 'en', resources: { en: { translation: {} } } })

const groupDefaults = {
  GroupRatio: '{"vip":2,"staff":3}',
  TopupGroupRatio: '{"staff":0}',
  UserUsableGroups: '{"vip":"Member"}',
  GroupGroupRatio: '{}',
  AutoGroups: '["vip"]',
  MaxTokenAutoGroups: 5,
  DefaultUseAutoGroup: false,
  GroupSpecialUsableGroup: '{}',
  GroupModelDescriptions: '{}',
}

const impact = {
  channels: 3,
  tokens: 101,
  chains: 8,
  users: 45,
  subscriptions: 12,
  activities: 9,
  preview_id: 'preview-1',
}
const endpoint = '/api/option/group_rename'

function renderPricing(overrides: Partial<typeof groupDefaults> = {}) {
  const user = userEvent.setup()
  const client = new QueryClient({
    defaultOptions: { mutations: { retry: false } },
  })
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true, data: impact } })
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const actions = document.createElement('div')
  document.body.append(actions)
  const page = () => (
    <QueryClientProvider client={client}>
      <SettingsPageProvider actionsContainer={actions}>
        <RatioSettingsCard
          visibleTabs={['groups']}
          modelDefaults={{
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
          }}
          groupDefaults={{ ...groupDefaults, ...overrides }}
          toolPricesDefault='{}'
        />
      </SettingsPageProvider>
    </QueryClientProvider>
  )
  const view = render(page())
  return { user, post, put, client, rerender: () => view.rerender(page()) }
}

function rename(before: string, after: string) {
  const input = screen.getByDisplayValue(before)
  fireEvent.change(input, { target: { value: after } })
  fireEvent.blur(input)
}

function button(name: string) {
  return screen.getByRole('button', { name })
}

afterEach(() => {
  cleanup()
  document.body.replaceChildren()
  vi.restoreAllMocks()
})

describe('pricing group rename', () => {
  it('stages names until Save, preserves restricted access and confirms only the previewed changes', async () => {
    const { user, post, put, client } = renderPricing()
    client.setQueryData(['keys'], [])
    client.setQueryData(['system-options'], {})
    rename('vip', 'vip2')
    rename('vip2', 'pro')
    rename('staff', 'team')
    expect(post).not.toHaveBeenCalled()
    await user.click(button('Switch to JSON'))
    expect(screen.getByRole('textbox', { name: 'Group ratios' })).toBeDisabled()
    await user.click(button('Switch to Visual'))
    await user.click(button('Save groups'))
    const preview = await screen.findByRole('dialog', {
      name: 'Review group changes',
    })
    const request = {
      repair: false,
      renames: [
        { old_group: 'vip', new_group: 'pro' },
        { old_group: 'staff', new_group: 'team' },
      ],
      options: {
        GroupRatio: '{"pro":2,"team":3}',
        TopupGroupRatio: '{"team":0}',
        UserUsableGroups: '{"pro":"Member"}',
      },
      baseline: {
        GroupRatio: groupDefaults.GroupRatio,
        TopupGroupRatio: groupDefaults.TopupGroupRatio,
        UserUsableGroups: groupDefaults.UserUsableGroups,
      },
    }
    expect(post).toHaveBeenCalledExactlyOnceWith(endpoint, request)
    for (const text of [
      'vip',
      'pro',
      'staff',
      'team',
      '3',
      '101',
      '8',
      '45',
      '12',
      '9',
    ]) {
      expect(within(preview).getByText(text)).toBeVisible()
    }
    await user.click(button('Cancel'))
    expect(post).toHaveBeenCalledTimes(1)
    expect(screen.getByDisplayValue('pro')).toBeVisible()
    await user.click(button('Save groups'))
    await user.click(
      await screen.findByRole('button', { name: 'Confirm and sync' })
    )
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    )
    expect(post).toHaveBeenNthCalledWith(2, endpoint, request)
    expect(post).toHaveBeenNthCalledWith(3, endpoint, {
      ...request,
      preview_id: 'preview-1',
    })
    expect(put).not.toHaveBeenCalled()
    expect(client.getQueryState(['keys'])?.isInvalidated).toBe(true)
    expect(client.getQueryState(['system-options'])?.isInvalidated).toBe(true)
    await user.click(button('Save groups'))
    expect(post).toHaveBeenCalledTimes(3)
    expect(put).not.toHaveBeenCalled()
  })

  it('reverts a duplicate target and saves added and reverted rows without migrating bindings', async () => {
    const { user, post, put } = renderPricing()
    rename('vip', 'pro')
    rename('staff', 'pro')
    expect(screen.getByDisplayValue('staff')).toBeVisible()
    rename('pro', 'vip')
    await user.click(button('Add group'))
    rename('group_1', 'new')
    await user.click(button('Save groups'))
    await waitFor(() =>
      expect(put).toHaveBeenCalledWith('/api/option/', {
        key: 'GroupRatio',
        value: '{"vip":2,"staff":3,"new":1}',
      })
    )
    expect(post).not.toHaveBeenCalled()
  })

  it('requires a new preview after an unsuccessful confirmation and keeps the pending rename intact', async () => {
    const { user, post, put } = renderPricing()
    rename('vip', 'premium')
    await user.click(button('Save groups'))
    const confirm = await screen.findByRole('button', {
      name: 'Confirm and sync',
    })
    post.mockResolvedValueOnce({
      data: { success: false, message: 'Stale preview' },
    })
    await user.click(confirm)
    expect(await screen.findByText('Stale preview')).toBeVisible()
    post.mockResolvedValueOnce({
      data: { success: true, data: { ...impact, preview_id: 'preview-2' } },
    })
    await user.click(button('Preview'))
    await user.click(
      await screen.findByRole('button', { name: 'Confirm and sync' })
    )
    expect(post).toHaveBeenLastCalledWith(
      endpoint,
      expect.objectContaining({
        preview_id: 'preview-2',
        renames: [{ old_group: 'vip', new_group: 'premium' }],
      })
    )
    expect(put).not.toHaveBeenCalled()
  })

  it('repairs only a retired group into a saved target and asks for confirmation', async () => {
    const { user, post, put } = renderPricing()
    await user.click(button('Repair historical group bindings'))
    const oldGroup = await screen.findByRole('textbox', {
      name: 'Previous group name',
    })
    expect(button('Preview')).toBeDisabled()
    await user.type(oldGroup, 'vip')
    expect(oldGroup).toHaveAttribute('aria-invalid', 'true')
    await user.clear(oldGroup)
    await user.type(oldGroup, 'retired')
    await user.click(screen.getByRole('combobox', { name: 'Target group' }))
    await user.click(await screen.findByRole('option', { name: 'vip' }))
    await user.click(button('Preview'))
    const body = {
      repair: true,
      renames: [{ old_group: 'retired', new_group: 'vip' }],
    }
    const confirm = await screen.findByRole('button', {
      name: 'Confirm and sync',
    })
    expect(post).toHaveBeenCalledExactlyOnceWith(endpoint, body)
    await user.click(confirm)
    expect(post).toHaveBeenLastCalledWith(endpoint, {
      ...body,
      preview_id: 'preview-1',
    })
    expect(put).not.toHaveBeenCalled()
  })

  it('preserves a staged rename on an unrelated settings rerender and includes typed edits with the API key names', async () => {
    const { user, post, rerender } = renderPricing()
    rename('staff', 'restricted')
    rerender()
    expect(screen.getByDisplayValue('restricted')).toBeVisible()
    fireEvent.change(screen.getByDisplayValue('5'), { target: { value: '6' } })
    await user.click(
      screen.getByRole('switch', { name: /Default to auto groups/ })
    )
    await user.click(button('Switch to JSON'))
    fireEvent.input(
      screen.getByRole('textbox', { name: 'Group model descriptions' }),
      { target: { value: '{"staff":{"test":"desc"}}' } }
    )
    await user.click(button('Save groups'))
    await screen.findByRole('button', { name: 'Confirm and sync' })
    expect(post).toHaveBeenCalledExactlyOnceWith(endpoint, {
      repair: false,
      renames: [{ old_group: 'staff', new_group: 'restricted' }],
      baseline: {
        GroupRatio: groupDefaults.GroupRatio,
        TopupGroupRatio: groupDefaults.TopupGroupRatio,
        MaxTokenAutoGroups: '5',
        DefaultUseAutoGroup: 'false',
        'group_ratio_setting.group_model_descriptions': '{}',
      },
      options: {
        GroupRatio: '{"vip":2,"restricted":3}',
        TopupGroupRatio: '{"restricted":0}',
        MaxTokenAutoGroups: '6',
        DefaultUseAutoGroup: 'true',
        'group_ratio_setting.group_model_descriptions':
          '{"staff":{"test":"desc"}}',
      },
    })
  })

  it('blocks unpaired JSON replacements, but saves plain additions without inferring a migration', async () => {
    const { user, post, put } = renderPricing()
    await user.click(button('Switch to JSON'))
    const input = screen.getByRole('textbox', { name: 'Group ratios' })
    fireEvent.input(input, { target: { value: '{"vip":2,"internal":3}' } })
    expect(button('Save groups')).toBeDisabled()
    expect(screen.getByRole('alert')).toHaveTextContent(/visual editor/)
    await user.click(button('Save groups'))
    expect(put).not.toHaveBeenCalled()
    expect(post).not.toHaveBeenCalled()
    const json = '{"vip":2,"staff":3,"internal":3}'
    fireEvent.input(input, { target: { value: json } })
    await user.click(button('Save groups'))
    await waitFor(() =>
      expect(put).toHaveBeenCalledWith('/api/option/', {
        key: 'GroupRatio',
        value: json,
      })
    )
    expect(post).not.toHaveBeenCalled()
  })

  it('rejects reserved names, ambiguous saved sources and invalid targets without corrupting an existing rename', async () => {
    const { user, post } = renderPricing()
    rename('vip', 'new')
    for (const name of [
      'vip',
      'default',
      'auto',
      'chain:x',
      '+:vip',
      '-:vip',
      ',',
      'no spaces',
      'x'.repeat(65),
    ]) {
      rename('staff', name)
      expect(screen.getByDisplayValue('staff')).toBeVisible()
    }
    await user.click(button('Save groups'))
    await screen.findByRole('button', { name: 'Confirm and sync' })
    expect(post).toHaveBeenCalledExactlyOnceWith(
      endpoint,
      expect.objectContaining({
        renames: [{ old_group: 'vip', new_group: 'new' }],
      })
    )
  })

  it('after a failed preview keeps the edited name and never sends a confirmation without a preview id', async () => {
    const { user, post, put } = renderPricing()
    post.mockResolvedValueOnce({
      data: { success: true, data: { ...impact, preview_id: '' } },
    })
    rename('vip', 'new')
    await user.click(button('Save groups'))
    expect(await screen.findByRole('alert')).toHaveTextContent('Request failed')
    expect(
      screen.queryByRole('button', { name: 'Confirm and sync' })
    ).not.toBeInTheDocument()
    await user.click(button('Cancel'))
    expect(screen.getByDisplayValue('new')).toBeVisible()
    expect(post).toHaveBeenCalledTimes(1)
    expect(put).not.toHaveBeenCalled()
  })

  it('does not turn auto into a priced group, grant access to private groups or discard existing nonzero ratios', async () => {
    const { user, post } = renderPricing({
      UserUsableGroups: '{"vip":"Member","auto":"Auto"}',
      TopupGroupRatio: '{"staff":0.5}',
      GroupSpecialUsableGroup: '{"vip":{"+:staff":"Staff"}}',
      GroupGroupRatio: '{"vip":{"staff":0.9}}',
    })
    rename('staff', 'restricted')
    await user.click(button('Save groups'))
    await screen.findByRole('button', { name: 'Confirm and sync' })
    expect(post).toHaveBeenCalledExactlyOnceWith(endpoint, {
      repair: false,
      renames: [{ old_group: 'staff', new_group: 'restricted' }],
      options: {
        GroupRatio: '{"vip":2,"restricted":3}',
        TopupGroupRatio: '{"restricted":0.5}',
      },
      baseline: {
        GroupRatio: groupDefaults.GroupRatio,
        TopupGroupRatio: '{"staff":0.5}',
      },
    })
  })

  it('prevents a repair from implicitly saving unsaved pricing edits', async () => {
    const { post } = renderPricing()
    fireEvent.change(screen.getByDisplayValue('2'), { target: { value: '4' } })
    expect(button('Repair historical group bindings')).toBeDisabled()
    expect(post).not.toHaveBeenCalled()
  })
})
