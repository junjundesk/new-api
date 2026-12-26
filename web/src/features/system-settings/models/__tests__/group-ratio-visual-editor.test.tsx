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
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import i18next from 'i18next'
import { initReactI18next } from 'react-i18next'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { GroupRatioVisualEditor } from '../group-ratio-visual-editor'

await i18next
  .use(initReactI18next)
  .init({ lng: 'en', resources: { en: { translation: {} } } })

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

it('stages Enter locally, restores Escape and never posts channel changes on blur', () => {
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true } })
  const onChange = vi.fn()
  render(
    <QueryClientProvider client={new QueryClient()}>
      <GroupRatioVisualEditor
        groupRatio='{"old":1}'
        topupGroupRatio='{}'
        userUsableGroups='{}'
        groupGroupRatio='{}'
        autoGroups='[]'
        maxTokenAutoGroupsField={null}
        groupSpecialUsableGroup='{}'
        groupModelDescriptions='{}'
        onChange={onChange}
      />
    </QueryClientProvider>
  )
  const input = screen.getByDisplayValue('old')
  input.focus()
  fireEvent.change(input, { target: { value: 'ignored' } })
  fireEvent.keyDown(input, { key: 'Escape' })
  expect(input).toHaveValue('old')
  expect(onChange).not.toHaveBeenCalled()
  input.focus()
  fireEvent.change(input, { target: { value: 'renamed' } })
  fireEvent.keyDown(input, { key: 'Enter' })
  expect(onChange).toHaveBeenCalledWith(
    'GroupRatio',
    JSON.stringify({ renamed: 1 }, null, 2)
  )
  expect(post).not.toHaveBeenCalled()
})
