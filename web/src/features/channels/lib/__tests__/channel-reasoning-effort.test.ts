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
import { describe, expect, it } from 'vitest'

import { channelSchema } from '../../types'
import {
  CHANNEL_FORM_DEFAULT_VALUES,
  channelFormSchema,
  transformChannelToFormDefaults,
  transformFormDataToCreatePayload,
  transformFormDataToUpdatePayload,
} from '../channel-form'

const form = () => ({
  ...CHANNEL_FORM_DEFAULT_VALUES,
  name: 'Upstream',
  models: 'model-a',
  key: 'test-key',
})

function channel(setting: string) {
  return channelSchema.parse({
    id: 1,
    type: 1,
    key: '',
    status: 1,
    name: 'Upstream',
    created_time: 0,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
    models: 'model-a',
    setting,
  })
}

describe('channel reasoning effort override', () => {
  it('defaults existing channels to follow without adding a force setting', () => {
    const defaults = transformChannelToFormDefaults(channel('{}'))

    expect(defaults.reasoning_effort).toBe('follow')
    const update = transformFormDataToUpdatePayload(defaults, 1)
    expect(JSON.parse(update.setting || '{}')).not.toHaveProperty(
      'reasoning_effort'
    )
  })

  it('persists the selected effort for create and edit and restores it on edit', () => {
    const data = { ...form(), reasoning_effort: 'xhigh' as const }
    expect(channelFormSchema.safeParse(data).success).toBe(true)

    const created = transformFormDataToCreatePayload(data).channel
    const updated = transformFormDataToUpdatePayload(data, 1)
    for (const payload of [created, updated]) {
      expect(JSON.parse(payload.setting || '{}').reasoning_effort).toBe('xhigh')
    }

    expect(
      transformChannelToFormDefaults(channel(updated.setting || '{}'))
        .reasoning_effort
    ).toBe('xhigh')
  })

  it('rejects reasoning levels outside the channel override options', () => {
    expect(
      channelFormSchema.safeParse({
        ...form(),
        reasoning_effort: 'low',
      }).success
    ).toBe(false)
  })
})
