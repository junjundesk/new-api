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
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, describe, expect, test, vi } from 'vitest'

import { GroupSelector, ModelGroupSelector } from '../../model-group-selector'

const i18n = createInstance()
await i18n.init({ lng: 'en', resources: { en: { translation: {} } } })
const groups = [
  { value: 'default', label: 'default', ratio: 1 },
  { value: 'vip', label: 'vip', ratio: 0.3 },
  { value: 'free', label: 'free', ratio: 0 },
]

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe('GroupSelector', () => {
  test('filters groups by billing ratio', async () => {
    const user = userEvent.setup()

    render(
      <I18nextProvider i18n={i18n}>
        <GroupSelector
          selectedGroup='default'
          groups={groups}
          onGroupChange={vi.fn()}
        />
      </I18nextProvider>
    )

    await user.click(screen.getByRole('combobox'))
    await user.type(
      await screen.findByPlaceholderText('Search groups...'),
      '0.3'
    )

    expect(
      await screen.findByRole('option', { name: 'vip · 0.3x' })
    ).toBeVisible()
    expect(
      screen.queryByRole('option', { name: 'default · 1x' })
    ).not.toBeInTheDocument()
  })
})

test.each([390, 1280])(
  'at %ipx the playground filters only the groups and selects the original group name',
  async (width) => {
    vi.stubGlobal('innerWidth', width)
    const user = userEvent.setup()
    const onGroupChange = vi.fn()
    render(
      <I18nextProvider i18n={i18n}>
        <ModelGroupSelector
          groups={groups}
          selectedGroup='default'
          onGroupChange={onGroupChange}
          models={[{ value: 'model-a', label: 'Model A' }]}
          selectedModel='model-a'
          onModelChange={vi.fn()}
        />
      </I18nextProvider>
    )
    await user.click(screen.getByRole('combobox'))
    const search = await screen.findByRole('searchbox', {
      name: 'Search groups...',
    })
    expect(
      screen.getByRole('button', { name: 'default · 1x', pressed: true })
    ).toBeVisible()
    await user.type(search, '0.3')
    expect(
      screen.queryByRole('button', { name: /default/ })
    ).not.toBeInTheDocument()
    expect(screen.getByRole('option', { name: 'Model A' })).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'vip · 0.3x' }))
    expect(onGroupChange).toHaveBeenCalledWith('vip')
    await user.clear(search)
    await user.type(search, '0x')
    expect(screen.getByRole('button', { name: 'free · 0x' })).toBeVisible()
    await user.type(search, '9')
    expect(screen.getByText('No group found.')).toBeVisible()
  }
)
