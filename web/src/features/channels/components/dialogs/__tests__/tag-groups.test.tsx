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
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { ChannelsProvider, useChannels } from '../../channels-provider'
import { EditTagDialog } from '../edit-tag-dialog'
import { TagBatchEditDialog } from '../tag-batch-edit-dialog'

const i18n = createInstance()
await i18n.init({ lng: 'en', resources: { en: { translation: {} } } })

function TagEditor(props: { editor: typeof EditTagDialog }) {
  const { currentTag, setCurrentTag } = useChannels()
  const Editor = props.editor
  return currentTag ? (
    <Editor open onOpenChange={() => setCurrentTag(null)} />
  ) : (
    <button type='button' onClick={() => setCurrentTag('primary')}>
      Edit
    </button>
  )
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

test.each([
  { name: 'Edit Tag', editor: EditTagDialog },
  { name: 'Batch Edit', editor: TagBatchEditDialog },
])(
  '$name submits only the group name after searching by ratio',
  async ({ editor }) => {
    const user = userEvent.setup()
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false, gcTime: 0 } },
    })
    vi.spyOn(api, 'get').mockImplementation(async (url) => {
      if (url === '/api/group/') {
        return {
          data: {
            success: true,
            data: ['default', 'vip'],
            ratios: { default: 1, vip: 0.3 },
          },
        }
      }
      return {
        data: {
          success: true,
          data: url === '/api/channel/tag/models' ? '' : [],
        },
      }
    })
    const save = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    render(
      <I18nextProvider i18n={i18n}>
        <QueryClientProvider client={client}>
          <ChannelsProvider>
            <TagEditor editor={editor} />
          </ChannelsProvider>
        </QueryClientProvider>
      </I18nextProvider>
    )
    await user.click(screen.getByRole('button', { name: 'Edit' }))
    const input = await screen.findByRole('combobox', { name: 'Groups' })
    await user.type(input, '0.3')
    await user.click(await screen.findByRole('option', { name: 'vip · 0.3x' }))
    expect(input).toHaveValue('')
    await user.tab()
    await waitFor(() => expect(input).toHaveAttribute('aria-expanded', 'false'))
    const dialog = within(screen.getByRole('dialog'))
    expect(dialog.getByText('vip · 0.3x')).toBeVisible()
    await user.click(dialog.getByRole('button', { name: 'Save Changes' }))
    expect(save.mock.calls[0]?.slice(0, 2)).toEqual([
      '/api/channel/tag',
      { tag: 'primary', groups: 'vip' },
    ])
  }
)
