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
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { RateLimitVisualEditor } from '../rate-limit-visual-editor'

let client: QueryClient

beforeEach(() => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: ['default', 'vip'],
      ratios: { default: 1, vip: 0.3 },
    },
  })
  client = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: 0 } },
  })
})

afterEach(() => {
  cleanup()
  client.clear()
  vi.restoreAllMocks()
})

describe('RateLimitVisualEditor', () => {
  test('filters configured groups by billing ratio', async () => {
    const i18n = createInstance()
    await i18n.init({
      lng: 'en',
      resources: { en: { translation: {} } },
    })
    const user = userEvent.setup()

    render(
      <I18nextProvider i18n={i18n}>
        <QueryClientProvider client={client}>
          <RateLimitVisualEditor
            value={JSON.stringify({
              default: [100, 50],
              vip: [200, 100],
            })}
            onChange={() => {}}
          />
        </QueryClientProvider>
      </I18nextProvider>
    )

    expect(await screen.findByText('default · 1x')).toBeVisible()
    await user.type(screen.getByPlaceholderText('Search groups...'), '0.3')

    expect(screen.getByText('vip · 0.3x')).toBeVisible()
    expect(screen.queryByText('default · 1x')).not.toBeInTheDocument()
  })
})
