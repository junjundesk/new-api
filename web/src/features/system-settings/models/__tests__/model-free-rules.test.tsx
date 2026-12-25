import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { initReactI18next } from 'react-i18next'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { getOptionValue } from '../../hooks/use-system-options'
import type { ModelFreeRule } from '../../types'
import { ModelFreeRulesSection } from '../model-free-rules-section'

await i18next.use(initReactI18next).init({
  lng: 'en',
  resources: {
    en: {
      translation: {
        'Match type for rule {{index}}': 'Match type for rule {{index}}',
        'Remove rule {{index}}': 'Remove rule {{index}}',
      },
    },
  },
})

function renderSection(value: ModelFreeRule[]) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const renderWithValue = (nextValue: ModelFreeRule[]) => (
    <QueryClientProvider client={queryClient}>
      <ModelFreeRulesSection value={nextValue} />
    </QueryClientProvider>
  )
  const view = render(renderWithValue(value))
  return {
    rerenderWithValue: (nextValue: ModelFreeRule[]) =>
      view.rerender(renderWithValue(nextValue)),
  }
}

describe('model free rules settings', () => {
  let putSpy: ReturnType<typeof vi.spyOn>

  beforeEach(() => {
    putSpy = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true, message: '' } })
    vi.spyOn(toast, 'success').mockImplementation(() => '')
    vi.spyOn(toast, 'info').mockImplementation(() => '')
    vi.spyOn(toast, 'error').mockImplementation(() => '')
  })

  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('reads existing rules from the system option', () => {
    const options = [
      {
        key: 'ModelFreeRules',
        value: JSON.stringify([
          { model: 'gpt-4o-mini', match_type: 'contains' },
        ]),
      },
    ]
    const settings = getOptionValue(options, {
      ModelFreeRules: [] as ModelFreeRule[],
    })

    renderSection(settings.ModelFreeRules)

    expect(
      (screen.getByRole('textbox', { name: 'Model name' }) as HTMLInputElement)
        .value
    ).toBe('gpt-4o-mini')
    expect(
      screen.getByRole('combobox', { name: 'Match type for rule 1' })
        .textContent
    ).toContain('Contains')
  })

  it('adds a rule and requires its model name before saving', async () => {
    const user = userEvent.setup()
    renderSection([])

    await user.click(screen.getByRole('button', { name: 'Add Rule' }))

    expect(
      screen
        .getByRole('textbox', { name: 'Model name' })
        .getAttribute('aria-invalid')
    ).toBe('true')
    expect(screen.getByText('Enter a model name.')).toBeTruthy()
    expect(
      (
        screen.getByRole('button', {
          name: 'Save Model Free Rules',
        }) as HTMLButtonElement
      ).disabled
    ).toBe(true)
  })

  it('edits a model and match type and saves a JSON option value', async () => {
    const user = userEvent.setup()
    renderSection([{ model: 'gpt-4o-mini', match_type: 'contains' }])
    const modelInput = screen.getByRole('textbox', { name: 'Model name' })
    await user.clear(modelInput)
    await user.type(modelInput, 'gpt-4o-mini-updated')

    await user.click(
      screen.getByRole('combobox', { name: 'Match type for rule 1' })
    )
    await user.click(screen.getByRole('option', { name: 'Equals' }))
    await user.click(
      screen.getByRole('button', { name: 'Save Model Free Rules' })
    )

    await waitFor(() => {
      expect(putSpy).toHaveBeenCalledWith('/api/option/', {
        key: 'ModelFreeRules',
        value: JSON.stringify([
          { model: 'gpt-4o-mini-updated', match_type: 'equals' },
        ]),
      })
    })
  })

  it('removes a rule from the editable list', async () => {
    const user = userEvent.setup()
    renderSection([{ model: 'gpt-4o-mini', match_type: 'contains' }])

    await user.click(screen.getByRole('button', { name: 'Remove rule 1' }))

    expect(screen.getByText('No free model rules configured')).toBeTruthy()
  })

  it('keeps a draft after a failed save and stale option refresh', async () => {
    const user = userEvent.setup()
    const savedRules = [
      { model: 'gpt-4o-mini', match_type: 'contains' as const },
    ]
    const view = renderSection(savedRules)
    const modelInput = screen.getByRole('textbox', { name: 'Model name' })
    await user.clear(modelInput)
    await user.type(modelInput, 'local-draft')
    putSpy.mockRejectedValueOnce(new Error('temporary failure'))

    await user.click(
      screen.getByRole('button', { name: 'Save Model Free Rules' })
    )
    await waitFor(() => {
      expect(
        (
          screen.getByRole('button', {
            name: 'Save Model Free Rules',
          }) as HTMLButtonElement
        ).disabled
      ).toBe(false)
    })

    view.rerenderWithValue(savedRules)

    expect(
      (screen.getByRole('textbox', { name: 'Model name' }) as HTMLInputElement)
        .value
    ).toBe('local-draft')
  })

  it('disables rule controls while a save is in flight', async () => {
    const user = userEvent.setup()
    let finishRequest: (() => void) | undefined
    putSpy.mockImplementation(async () => {
      await new Promise<void>((resolve) => {
        finishRequest = resolve
      })
      return { data: { success: true, message: '' } }
    })
    renderSection([{ model: 'gpt-4o-mini', match_type: 'contains' }])

    await user.click(
      screen.getByRole('button', { name: 'Save Model Free Rules' })
    )
    await waitFor(() => {
      expect(
        (screen.getByRole('button', { name: 'Saving...' }) as HTMLButtonElement)
          .disabled
      ).toBe(true)
    })

    expect(
      (screen.getByRole('textbox', { name: 'Model name' }) as HTMLInputElement)
        .disabled
    ).toBe(true)
    expect(
      (
        screen.getByRole('combobox', {
          name: 'Match type for rule 1',
        }) as HTMLButtonElement
      ).disabled
    ).toBe(true)
    expect(
      (
        screen.getByRole('button', {
          name: 'Remove rule 1',
        }) as HTMLButtonElement
      ).disabled
    ).toBe(true)
    expect(
      (screen.getByRole('button', { name: 'Add Rule' }) as HTMLButtonElement)
        .disabled
    ).toBe(true)

    finishRequest?.()
    await waitFor(() => {
      expect(
        screen.getByRole('button', { name: 'Save Model Free Rules' })
      ).toBeTruthy()
    })
  })
})
