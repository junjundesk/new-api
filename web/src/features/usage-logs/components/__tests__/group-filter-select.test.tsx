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

import { GroupFilterSelect } from '../group-filter-select'

const i18n = createInstance()
await i18n.init({ lng: 'en', resources: { en: { translation: {} } } })
afterEach(cleanup)

function renderFilter(value?: string) {
  const onChange = vi.fn()
  render(
    <I18nextProvider i18n={i18n}>
      <GroupFilterSelect
        value={value}
        groups={['default', 'VIP', 'k12']}
        ratios={{ default: 1, VIP: 0.3, k12: 0.03 }}
        onChange={onChange}
      />
    </I18nextProvider>
  )
  return onChange
}

describe('log group filter select', () => {
  test.each([
    [undefined, 'All Groups'],
    ['VIP', 'VIP · 0.3x'],
    ['legacy-group', 'legacy-group'],
  ])('when group is %s the trigger shows %s', (value, label) => {
    renderFilter(value)
    expect(screen.getByRole('combobox')).toHaveTextContent(label)
  })

  test('searching by ratio and pressing Enter applies only the matching group name', async () => {
    const user = userEvent.setup()
    const onChange = renderFilter('default')
    const trigger = screen.getByRole('combobox')
    await user.click(trigger)
    const search = await screen.findByPlaceholderText('Search groups...')
    await user.type(search, '0.3')
    expect(screen.getAllByRole('option')).toHaveLength(1)
    expect(screen.getByRole('option', { name: 'VIP · 0.3x' })).toBeVisible()
    expect(onChange).not.toHaveBeenCalled()
    await user.keyboard('{Enter}')
    expect(onChange).toHaveBeenCalledWith('VIP')
    expect(trigger).toHaveAttribute('aria-expanded', 'false')
  })

  test('choosing all groups clears a deep-linked group', async () => {
    const user = userEvent.setup()
    const onChange = renderFilter('legacy-group')
    await user.click(screen.getByRole('combobox'))
    await user.click(await screen.findByRole('option', { name: 'All Groups' }))
    expect(onChange).toHaveBeenCalledWith(undefined)
  })
})
