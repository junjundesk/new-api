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
import { useState } from 'react'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { IssueKeyDialog } from '../components/issue-key-dialog'

vi.mock('@/lib/api', () => ({ api: { get: vi.fn(), post: vi.fn() } }))

const en = createInstance()
await en.init({ lng: 'en', resources: { en: { translation: {} } } })

function DialogHost() {
  const [open, setOpen] = useState(true)
  return open ? (
    <IssueKeyDialog onClose={() => setOpen(false)} onIssued={() => {}} />
  ) : (
    <button type='button' onClick={() => setOpen(true)}>
      Open
    </button>
  )
}

function renderForm() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={en}>
        <DialogHost />
      </I18nextProvider>
    </QueryClientProvider>
  )
  return userEvent.setup()
}

beforeEach(() => {
  vi.mocked(api.get).mockResolvedValue({
    data: {
      success: true,
      data: { items: [{ id: 7, name: 'Partner', status: 2 }] },
    },
  })
  vi.mocked(api.post).mockResolvedValue({
    data: { success: true, data: { key: 'sk-ext-example' } },
  })
})
afterEach(() => {
  cleanup()
  vi.resetAllMocks()
})

it('binds a disabled channel without authorizing disabled calls by default and clears the issued key when the dialog closes', async () => {
  const user = renderForm()
  await user.selectOptions(
    screen.getByLabelText('Bound channel'),
    await screen.findByRole('option', { name: '#7 · Partner · Disabled' })
  )
  await user.type(screen.getByLabelText('Key name'), 'Partner A')
  expect(
    screen.getByRole('switch', { name: 'Allow calls while manually disabled' })
  ).not.toBeChecked()
  await user.click(screen.getByRole('button', { name: 'Issue external key' }))
  const input = await screen.findByLabelText('External key')
  expect(input).toHaveAttribute('type', 'password')
  await user.click(screen.getByRole('button', { name: 'Show' }))
  expect(input).toHaveAttribute('type', 'text')
  expect(input).toHaveValue('sk-ext-example')
  expect(api.post).toHaveBeenCalledWith(
    '/api/channel/external-keys',
    { name: 'Partner A', channel_id: 7, allow_disabled: false },
    expect.any(Object)
  )
  await user.click(screen.getByText('Close', { selector: 'button' }))
  await user.click(screen.getByRole('button', { name: 'Open' }))
  expect(screen.queryByDisplayValue('sk-ext-example')).not.toBeInTheDocument()
})

it('rejects missing binding details before requesting a credential', async () => {
  const user = renderForm()
  await user.click(screen.getByRole('button', { name: 'Issue external key' }))
  expect(
    await screen.findByText('Enter a valid key name (up to 50 bytes).')
  ).toBeVisible()
  expect(screen.getByLabelText('Bound channel')).toHaveAttribute(
    'aria-invalid',
    'true'
  )
  expect(api.post).not.toHaveBeenCalled()
})

it('keeps the binding editable and does not show a secret when issuance fails', async () => {
  vi.mocked(api.post).mockResolvedValue({
    data: { success: false, message: 'Channel was deleted' },
  })
  const user = renderForm()
  await user.selectOptions(
    screen.getByLabelText('Bound channel'),
    await screen.findByRole('option', { name: '#7 · Partner · Disabled' })
  )
  await user.type(screen.getByLabelText('Key name'), 'Partner B')
  await user.click(
    screen.getByRole('switch', { name: 'Allow calls while manually disabled' })
  )
  await user.click(screen.getByRole('button', { name: 'Issue external key' }))
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'Channel was deleted'
  )
  expect(
    screen.getByRole('switch', { name: 'Allow calls while manually disabled' })
  ).toBeChecked()
  expect(screen.queryByLabelText('External key')).not.toBeInTheDocument()
})
