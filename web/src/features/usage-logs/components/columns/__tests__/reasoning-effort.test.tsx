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
import { cleanup, render, screen } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, expect, test } from 'vitest'

import zh from '@/i18n/locales/zh.json'

import { LOG_TYPE_ENUM } from '../../../constants'
import { useCommonLogsColumns } from '../common-logs-columns'

afterEach(cleanup)

async function renderModelCell(
  effort: unknown,
  type: number,
  isAdmin: boolean,
  modelName = 'gpt-6.3-astra',
  requestPath?: string
) {
  const i18n = createInstance()
  await i18n.init({ lng: 'zh', resources: { zh } })
  const log = {
    type,
    model_name: modelName,
    other: JSON.stringify({
      request_path: requestPath,
      reasoning_effort: effort,
      admin_info: { is_model_mapped: true, upstream_model_name: 'private-id' },
    }),
  }
  function ModelCell() {
    const column = useCommonLogsColumns(isAdmin).find(
      (col) => 'accessorKey' in col && col.accessorKey === 'model_name'
    )
    return flexRender(column?.cell, { row: { original: log } } as never)
  }
  render(
    <I18nextProvider i18n={i18n}>
      <ModelCell />
    </I18nextProvider>
  )
}

test.each([
  ['persistent', LOG_TYPE_ENUM.CONSUME, false],
  ['persistent', LOG_TYPE_ENUM.ERROR, true],
  ['xhigh', LOG_TYPE_ENUM.CONSUME, true],
] as const)(
  'shows %s under the model for log type %i (admin: %s)',
  async (effort, type, isAdmin) => {
    await renderModelCell(effort, type, isAdmin)
    expect(screen.getByText('gpt-6.3-astra')).toBeVisible()
    expect(screen.getByText(effort)).toBeVisible()
    expect(screen.getByTitle(`推理强度: ${effort}`)).toBeVisible()
    expect(screen.queryByText('private-id')).not.toBeInTheDocument()
  }
)

test.each([undefined, '   ', { invalid: true }])(
  'omits a missing or invalid effort (%j) without hiding the model',
  async (effort) => {
    await renderModelCell(effort, LOG_TYPE_ENUM.CONSUME, false)
    expect(screen.getByText('gpt-6.3-astra')).toBeVisible()
    expect(screen.queryByTitle(/推理强度/)).not.toBeInTheDocument()
  }
)

test.each([
  ['deepseek-flash', '/v1/responses', 'disabled', 'disabled'],
  ['deepseek-flash', '/v1/responses', undefined, '未知'],
  ['claude-test', '/v1/messages', 'max', 'max'],
  [
    'gemini-test',
    '/v1beta/models/gemini-test:streamGenerateContent',
    undefined,
    '未知',
  ],
  ['gemini-test', '/v1/models/gemini-test:generateContent', undefined, '未知'],
] as const)(
  'shows %s on %s with recorded effort %s as %s',
  async (modelName, path, effort, expected) => {
    await renderModelCell(effort, LOG_TYPE_ENUM.CONSUME, false, modelName, path)
    expect(screen.getByText(modelName)).toBeVisible()
    expect(screen.getByTitle(`推理强度: ${expected}`)).toBeVisible()
  }
)

test.each([
  '/v1/embeddings',
  '/v1beta/models/gemini-test:embedContent',
  '/v1/images/generations',
])(
  'does not add a reasoning placeholder for %s',
  async (path) => {
    await renderModelCell(
      undefined,
      LOG_TYPE_ENUM.CONSUME,
      true,
      'test-model',
      path
    )
    expect(screen.queryByTitle(/推理强度/)).not.toBeInTheDocument()
  }
)
