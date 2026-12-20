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
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, expect, test, vi } from 'vitest'

import { FlowNodeFilterControl } from '../flow-node-filter'

afterEach(cleanup)

test('a ratio search selects the original group node and excludes a model with the same name', async () => {
  const i18n = createInstance()
  await i18n.init({ lng: 'en', resources: { en: { translation: {} } } })
  const user = userEvent.setup()
  const onToggleNode = vi.fn()
  const shared = { label: 'vip', color: 'red', valueLabel: '2', valueRaw: 2 }
  render(
    <I18nextProvider i18n={i18n}>
      <FlowNodeFilterControl
        stages={['group', 'model']}
        stageLabels={{
          group: 'Group',
          model: 'Model',
          user: 'User',
          node: 'Node',
          channel: 'Channel',
          token: 'Token',
        }}
        options={[
          { ...shared, kind: 'group', value: 'group:vip' },
          { ...shared, kind: 'model', value: 'model:vip' },
        ]}
        groupRatios={{ vip: 0.3 }}
        metricLabel='Requests'
        formatMetricValue={String}
        selectedNodes={[]}
        onToggleNode={onToggleNode}
        onClearNodes={vi.fn()}
        onRemoveNode={vi.fn()}
      />
    </I18nextProvider>
  )
  await user.click(screen.getByRole('button', { name: 'Filter by node' }))
  await user.type(await screen.findByPlaceholderText('Filter by node'), '0.3')
  expect(screen.getAllByRole('option')).toHaveLength(1)
  await user.click(screen.getByRole('option', { name: /vip · 0\.3x/ }))
  expect(onToggleNode).toHaveBeenCalledWith({ kind: 'group', id: 'group:vip' })
})
