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
import { cleanup, render, screen, within } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, expect, test } from 'vitest'

import { LOG_TYPE_ENUM } from '../../../constants'
import { usageLogSchema } from '../../../data/schema'
import { DetailsDialog } from '../details-dialog'

afterEach(cleanup)

test.each([
  { chain: undefined, expected: 'Unknown' },
  { chain: ['OpenAI Responses'], expected: 'Native format' },
  {
    chain: ['OpenAI Responses', 'OpenAI Compatible'],
    expected: 'OpenAI Responses -> OpenAI Compatible',
  },
])('shows $expected for the recorded error log chain $chain', async (tc) => {
  const i18n = createInstance()
  await i18n.init({ lng: 'en', resources: { en: { translation: {} } } })
  const log = usageLogSchema.parse({
    id: 1,
    user_id: 1,
    created_at: 1,
    type: LOG_TYPE_ENUM.ERROR,
    content: 'status_code=429, Credits has no remaining quota',
    other: JSON.stringify({
      request_path: '/v1/responses',
      request_conversion: tc.chain,
    }),
  })
  render(
    <I18nextProvider i18n={i18n}>
      <DetailsDialog log={log} isAdmin open onOpenChange={() => undefined} />
    </I18nextProvider>
  )

  const conversion = within(
    screen.getByRole('group', { name: 'Request Conversion' })
  )
  expect(conversion.getByText(tc.expected)).toBeVisible()
  if (!tc.chain) {
    expect(conversion.queryByText('Native format')).not.toBeInTheDocument()
  }
  expect(conversion.getByText('Incoming path')).toBeVisible()
  expect(conversion.getByText('/v1/responses')).toBeVisible()
})
