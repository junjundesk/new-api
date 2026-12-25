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
import { afterEach, describe, expect, it, vi } from 'vitest'

import { FetchModelsDialog } from '../fetch-models-dialog'

vi.mock('../../channels-provider', () => ({
  useChannels: () => ({ currentRow: null }),
}))

const i18n = createInstance()
await i18n.init({
  lng: 'en',
  resources: { en: { translation: {} } },
  interpolation: { escapeValue: false },
})

afterEach(cleanup)

function renderDialog(existingModels: string[], fetchedModels: string[]) {
  const onModelsSelected = vi.fn()
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })

  render(
    <QueryClientProvider client={queryClient}>
      <I18nextProvider i18n={i18n}>
        <FetchModelsDialog
          open
          onOpenChange={() => {}}
          onModelsSelected={onModelsSelected}
          existingModelsOverride={existingModels}
          customFetcher={async () => fetchedModels}
        />
      </I18nextProvider>
    </QueryClientProvider>
  )

  return onModelsSelected
}

describe('fetch models dialog filtered selection', () => {
  it('reselects filtered models from another tab while keeping prior selections', async () => {
    const onModelsSelected = renderDialog(
      ['openai/common-model', 'anthropic/keep-selected'],
      [
        'openai/common-model',
        'anthropic/common-model',
        'gemini/common-model',
        'anthropic/keep-selected',
      ]
    )
    const user = userEvent.setup()

    const search = await screen.findByRole('textbox')
    await user.type(search, 'common-model')
    await user.click(screen.getByRole('tab', { name: /Existing Models/ }))
    await user.click(
      screen.getByRole('checkbox', { name: 'openai/common-model' })
    )
    await user.click(screen.getByRole('tab', { name: /New Models/ }))

    const selectFiltered = await screen.findByRole('button', {
      name: 'Select all (filtered)',
    })
    await user.click(search)
    await user.tab()
    expect(selectFiltered).toHaveFocus()
    await user.keyboard('{Enter}')
    await user.click(screen.getByRole('button', { name: 'Save Models' }))

    expect(onModelsSelected).toHaveBeenCalledWith([
      'anthropic/keep-selected',
      'openai/common-model',
      'anthropic/common-model',
      'gemini/common-model',
    ])
  })

  it('disables filtered selection when the search has no results and does not save', async () => {
    const onModelsSelected = renderDialog(
      ['openai/available-model'],
      ['openai/available-model']
    )
    const user = userEvent.setup()

    await user.type(await screen.findByRole('textbox'), 'no-match')

    const selectFiltered = await screen.findByRole('button', {
      name: 'Select all (filtered)',
    })
    expect(selectFiltered).toBeDisabled()

    await user.click(selectFiltered)
    expect(onModelsSelected).not.toHaveBeenCalled()
  })
})
