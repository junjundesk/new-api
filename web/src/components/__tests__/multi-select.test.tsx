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

import { MultiSelect } from '../multi-select'

afterEach(cleanup)

describe('MultiSelect', () => {
  test.each(['0.3', '0.3x', 'vip-id'])(
    'searching for %s selects the original value',
    async (query) => {
      const i18n = createInstance()
      await i18n.init({
        lng: 'en',
        resources: { en: { translation: {} } },
      })
      const user = userEvent.setup()
      const onChange = vi.fn()

      render(
        <I18nextProvider i18n={i18n}>
          <MultiSelect
            options={[
              { value: 'default', label: 'default · 1x' },
              { value: 'vip-id', label: 'Priority · 0.3x' },
              { value: 'trial', label: 'Trial · 0.03x' },
            ]}
            selected={[]}
            onChange={onChange}
            ariaLabel='Groups'
          />
        </I18nextProvider>
      )

      const input = screen.getByLabelText('Groups')
      await user.type(input, query)

      const option = await screen.findByRole('option', {
        name: 'Priority · 0.3x',
      })
      expect(screen.getAllByRole('option')).toHaveLength(1)
      await user.click(option)
      expect(onChange).toHaveBeenCalledWith(['vip-id'])
    }
  )
})
