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
import { flexRender } from '@tanstack/react-table'
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, expect, test } from 'vitest'

import zh from '@/i18n/locales/zh.json'

import {
  UsageLogsProvider,
  useUsageLogsContext,
} from '../../usage-logs-provider'
import { useCommonLogsColumns } from '../common-logs-columns'

const endpointFallback = { admin_info: { channel_endpoint_fallback: true } }
const badge = { name: '兜底上游' }

async function renderChannelCell(other: object, isAdmin = true) {
  const i18n = createInstance()
  await i18n.init({ lng: 'zh', resources: { zh } })
  const log = {
    type: 2,
    channel: 12,
    channel_name: '香港节点',
    other: JSON.stringify(other),
  }

  function ChannelCell() {
    const { setSensitiveVisible } = useUsageLogsContext()
    const column = useCommonLogsColumns(isAdmin).find(
      (col) => col.id === 'channel'
    )
    return (
      <>
        <button type='button' onClick={() => setSensitiveVisible(false)}>
          Hide sensitive values
        </button>
        {flexRender(column?.cell, { row: { original: log } } as never)}
      </>
    )
  }

  render(
    <I18nextProvider i18n={i18n}>
      <UsageLogsProvider>
        <ChannelCell />
      </UsageLogsProvider>
    </I18nextProvider>
  )
}

afterEach(cleanup)

test('hovering the endpoint badge identifies the primary channel and the upstream used', async () => {
  await renderChannelCell(endpointFallback)
  const trigger = screen.getByRole('button', badge)
  expect(trigger).toHaveTextContent('兜')
  await userEvent.setup().hover(trigger)
  const info = await screen.findByRole('dialog', badge)
  expect(info).toHaveTextContent('主渠道：#12 · 香港节点')
  expect(info).toHaveTextContent('实际使用：该渠道的兜底上游')
})

test('tapping the badge with sensitive values hidden shows only the channel ID', async () => {
  await renderChannelCell(endpointFallback)
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Hide sensitive values' }))
  await user.pointer({ keys: '[TouchA]', target: screen.getByRole('button', badge) })
  expect(await screen.findByRole('dialog', badge)).toHaveTextContent('主渠道：#12')
  expect(screen.queryByText(/香港节点/)).not.toBeInTheDocument()
})

test('the focused endpoint badge opens with Enter and closes with Escape', async () => {
  await renderChannelCell(endpointFallback)
  const user = userEvent.setup()
  const trigger = screen.getByRole('button', badge)
  act(() => trigger.focus())
  await user.keyboard('{Enter}')
  expect(await screen.findByRole('dialog', badge)).toBeVisible()
  expect(trigger).toHaveAttribute('aria-expanded', 'true')
  await user.keyboard('{Escape}')
  await waitFor(() => expect(trigger).toHaveAttribute('aria-expanded', 'false'))
})

test.each([
  ['a direct request', {}, true],
  ['a model fallback alone', { fallback: { from_model: 'chat', to_model: 'alternate' } }, true],
  ['a non-admin view', endpointFallback, false],
] as const)('%s has no channel endpoint badge', async (_case, other, isAdmin) => {
  await renderChannelCell(other, isAdmin)
  expect(screen.queryByRole('button', badge)).not.toBeInTheDocument()
})
