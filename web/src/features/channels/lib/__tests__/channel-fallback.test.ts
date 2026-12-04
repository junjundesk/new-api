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
  createChannelFormSchema,
  transformChannelToFormDefaults,
  transformFormDataToCreatePayload,
  transformFormDataToUpdatePayload,
} from '../channel-form'

const enabledForm = {
  ...CHANNEL_FORM_DEFAULT_VALUES,
  name: 'Upstream',
  models: 'model-a',
  key: 'primary-test-key',
  base_urls: ['https://primary.example', 'https://mirror.example'],
  model_group_ratios: [{ model: 'model-a', ratio: '0.8' }],
  fallback_enabled: true,
  fallback_base_url: ' https://fallback.example/provider/ ',
  fallback_key: 'fallback-test-key',
}

const savedChannel = channelSchema.parse({
  id: 7,
  type: 1,
  key: '',
  status: 1,
  name: 'Upstream',
  models: 'model-a',
  created_time: 0,
  test_time: 0,
  response_time: 0,
  balance_updated_time: 0,
  fallback_enabled: true,
  fallback_base_url: 'https://saved.example',
})

describe('channel fallback configuration', () => {
  it('creates a separate credential and URL without changing the primary addresses, provider settings or billing', () => {
    const primary = transformFormDataToCreatePayload({
      ...enabledForm,
      fallback_enabled: false,
    }).channel
    const { channel } = transformFormDataToCreatePayload(
      channelFormSchema.parse(enabledForm)
    )
    expect(channel).toEqual({
      ...primary,
      fallback_enabled: true,
      fallback_base_url: 'https://fallback.example/provider',
      fallback_key: 'fallback-test-key',
    })
    expect(primary).not.toHaveProperty('fallback_base_url')
    expect(primary).not.toHaveProperty('fallback_key')
  })

  it('never hydrates a read-back credential and omits all fallback fields on an unrelated edit', () => {
    const detail = { ...savedChannel, fallback_key: 'must-not-be-read' }
    const form = transformChannelToFormDefaults(detail)
    expect(form.fallback_key).toBe('')
    const update = transformFormDataToUpdatePayload(
      { ...form, weight: 3 },
      detail.id,
      detail
    )
    expect(update.weight).toBe(3)
    expect(update).not.toHaveProperty('fallback_enabled')
    expect(update).not.toHaveProperty('fallback_base_url')
    expect(update).not.toHaveProperty('fallback_key')
  })

  it('creates an endpoint-only wildcard mapping without adding primary candidates', () => {
    const form = channelFormSchema.parse({
      ...enabledForm,
      fallback_model_mapping: '{"model-*":"deployment"}',
    })
    const created = transformFormDataToCreatePayload(form).channel
    expect(created.fallback_model_mapping).toBe('{"model-*":"deployment"}')
    expect(created.model_mapping).toBeNull()
  })

  it('does not send unchanged mappings after reformatting, or disabled mapping drafts', () => {
    const detail = {
      ...savedChannel,
      fallback_model_mapping: '{"a":"up-a","b":"up-b"}',
    }
    const form = {
      ...transformChannelToFormDefaults(detail),
      fallback_model_mapping: '{ "b":"up-b", "a":"up-a" }',
    }
    expect(
      transformFormDataToUpdatePayload(form, 7, detail)
    ).not.toHaveProperty('fallback_model_mapping')
    const disabled = channelFormSchema.parse({
      ...form,
      fallback_enabled: false,
      fallback_model_mapping: 'invalid draft',
    })
    expect(
      transformFormDataToUpdatePayload(disabled, 7, detail)
    ).not.toHaveProperty('fallback_model_mapping')
  })

  it.each([
    '{"model":["a","b"]}',
    '{"model":" "}',
    '{"model":"a b"}',
    '{"model":"a*"}',
    '{"mo*del":"a"}',
    '{"":"a"}',
  ])('rejects invalid endpoint mapping %s before save', (raw) => {
    const result = channelFormSchema.safeParse({
      ...enabledForm,
      fallback_model_mapping: raw,
    })
    expect(result.error?.issues[0].path).toEqual(['fallback_model_mapping'])
  })

  it('updates the URL on a saved fallback without resending either credential', () => {
    const form = createChannelFormSchema(
      transformChannelToFormDefaults(savedChannel)
    ).parse({
      ...transformChannelToFormDefaults(savedChannel),
      fallback_base_url: 'https://replacement.example/',
      fallback_key: '  ',
    })
    const update = transformFormDataToUpdatePayload(
      form,
      savedChannel.id,
      savedChannel
    )
    expect(update).not.toHaveProperty('fallback_enabled')
    expect(update.fallback_base_url).toBe('https://replacement.example')
    expect(update).not.toHaveProperty('fallback_key')
    expect(update).not.toHaveProperty('key')
  })

  it('rotates just the fallback credential without using the primary key update mode', () => {
    const form = {
      ...transformChannelToFormDefaults(savedChannel),
      fallback_key: 'rotated-test-key',
    }
    const update = transformFormDataToUpdatePayload(
      form,
      savedChannel.id,
      savedChannel
    )
    expect(update.fallback_key).toBe('rotated-test-key')
    expect(update).not.toHaveProperty('fallback_enabled')
    expect(update).not.toHaveProperty('fallback_base_url')
    expect(update).not.toHaveProperty('key')
    expect(update).not.toHaveProperty('key_mode')
  })

  it('sends an explicit disable without the hidden draft and requires a fresh credential after removal', () => {
    const disabled = createChannelFormSchema(
      transformChannelToFormDefaults(savedChannel)
    ).parse({
      ...enabledForm,
      fallback_enabled: false,
      fallback_base_url: 'not a URL',
    })
    const update = transformFormDataToUpdatePayload(
      disabled,
      savedChannel.id,
      savedChannel
    )
    expect(update.fallback_enabled).toBe(false)
    expect(update).not.toHaveProperty('fallback_key')
    expect(update).not.toHaveProperty('fallback_base_url')
    const reopened = transformChannelToFormDefaults({
      ...savedChannel,
      fallback_enabled: false,
      fallback_base_url: '',
    })
    const result = channelFormSchema.safeParse({
      ...reopened,
      fallback_enabled: true,
      fallback_base_url: 'https://new.example',
    })
    expect(result.error?.issues.map((issue) => issue.path)).toEqual([
      ['fallback_key'],
    ])
  })

  it('requires an absolute HTTP(S) URL and a nonblank separate credential on first enable', () => {
    for (const url of [
      '',
      '/relative',
      'ftp://upstream.example',
      'https://user:secret@upstream.example',
      'https://upstream.example?token=secret',
      'https://upstream.example#fragment',
      'http://upstream.example:0',
    ]) {
      const result = channelFormSchema.safeParse({
        ...enabledForm,
        fallback_base_url: url,
        fallback_key: ' ',
      })
      expect(result.error?.issues.map((issue) => issue.path)).toEqual([
        ['fallback_base_url'],
        ['fallback_key'],
      ])
    }
  })

  it('validates one provider credential even when the primary supports a key pool', () => {
    const vertex = {
      ...enabledForm,
      type: 41,
      other: 'us-central1',
      multi_key_mode: 'multi_to_single',
      key: '[{"project_id":"primary"}]',
    }
    expect(
      channelFormSchema.safeParse({
        ...vertex,
        fallback_key:
          '{"project_id":"backup", "client_email":"client@example.test", "private_key":"fixture"}',
      }).success
    ).toBe(true)
    expect(
      channelFormSchema.safeParse({
        ...vertex,
        fallback_key: '[{"project_id":"backup"}]',
      }).error?.issues[0].path
    ).toEqual(['fallback_key'])
    const incomplete = channelFormSchema.safeParse({
      ...vertex,
      fallback_key: '{"project_id":"backup"}',
    })
    expect(incomplete.error?.issues[0].path).toEqual(['fallback_key'])
    const apiKey = {
      ...vertex,
      multi_key_mode: 'single',
      vertex_key_type: 'api_key',
      key: 'primary-api-key',
    }
    expect(
      channelFormSchema.safeParse({ ...apiKey, fallback_key: 'backup-api-key' })
        .success
    ).toBe(true)
    expect(
      channelFormSchema.safeParse({
        ...apiKey,
        fallback_key: '{"project_id":"backup"}',
      }).error?.issues[0].path
    ).toEqual(['fallback_key'])
    const codex = {
      ...enabledForm,
      type: 57,
      key: '{"access_token":"primary","account_id":"a"}',
    }
    expect(
      channelFormSchema.safeParse({
        ...codex,
        fallback_key: '{"access_token":"backup"}',
      }).error?.issues[0].path
    ).toEqual(['fallback_key'])
  })

  it.each([
    { from: { type: 1 }, to: { type: 14 }, key: 'new-provider-key' },
    {
      from: { type: 33 },
      to: { aws_key_type: 'api_key' as const },
      key: 'new-key|us-east-1',
    },
    {
      from: { type: 41, other: 'us-central1' },
      to: { vertex_key_type: 'api_key' as const },
      key: 'new-vertex-key',
    },
  ])(
    'requires a replacement credential when switching from $from to $to with fallback enabled',
    ({ from, to, key }) => {
      const saved = transformChannelToFormDefaults({ ...savedChannel, ...from })
      const schema = createChannelFormSchema(saved)
      expect(schema.safeParse(saved).success).toBe(true)
      const edited = { ...saved, ...to }
      expect(
        schema.safeParse(edited).error?.issues.map((issue) => issue.path)
      ).toEqual([['fallback_key']])
      expect(schema.safeParse({ ...edited, fallback_key: key }).success).toBe(
        true
      )
      expect(
        schema.safeParse({ ...edited, fallback_enabled: false }).success
      ).toBe(true)
    }
  )

  it('does not accept a separate key pool in the fallback credential field', () => {
    for (const fallback_key of ['first\nsecond', '["first", "second"]']) {
      const result = channelFormSchema.safeParse({
        ...enabledForm,
        fallback_key,
      })
      expect(result.error?.issues[0].path).toEqual(['fallback_key'])
    }
  })

  it.each([2, 5, 18])(
    'rejects fallback on non-HTTP channel type %i without blocking its normal configuration',
    (type) => {
      const form = { ...enabledForm, type, other: 'v2.1' }
      expect(channelFormSchema.safeParse(form).error?.issues[0].path).toEqual([
        'fallback_enabled',
      ])
      expect(
        channelFormSchema.safeParse({ ...form, fallback_enabled: false })
          .success
      ).toBe(true)
    }
  )
})
