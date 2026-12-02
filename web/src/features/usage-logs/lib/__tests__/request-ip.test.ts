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
import assert from 'node:assert/strict'

import { describe, test } from 'vitest'

import { getCommonLogColumnIp, getRequestIpForDisplay } from '../format'

describe('common log IP column', () => {
  const primary = '192.0.2.10'
  const real = { header: 'x-ReAl-iP', ip: '192.0.2.20' }
  const cdn = { header: 'CF-Connecting-IP', ip: '2001:db8::1' }

  test.each([
    { name: 'single CDN match', candidates: [cdn], expected: cdn.ip },
    { name: 'CDN match plus X-Real-IP', candidates: [cdn, real], expected: cdn.ip },
    { name: 'only X-Real-IP', candidates: [real], expected: primary },
    {
      name: 'two rules reporting the same IP',
      candidates: [cdn, { header: 'True-Client-IP', ip: cdn.ip }],
      expected: primary,
    },
  ])('$name', ({ candidates, expected }) => {
    assert.equal(
      getCommonLogColumnIp('192.0.2.1', { request_ip: primary, cdn_ip_candidates: candidates }),
      expected
    )
  })

  test('keeps the stored log IP for logs without admin metadata', () => {
    assert.equal(getCommonLogColumnIp(primary, undefined), primary)
  })
})

describe('request IP display', () => {
  test('uses the complete admin request IP when an admin views a usage log', () => {
    assert.equal(
      getRequestIpForDisplay(
        '192.0.2.10',
        { request_ip: '203.0.113.42' },
        true
      ),
      '203.0.113.42'
    )
  })

  test('does not expose admin-only request IP data to non-admin viewers', () => {
    assert.equal(
      getRequestIpForDisplay('', { request_ip: '203.0.113.42' }, false),
      ''
    )
  })

  test('falls back to the legacy log IP when admin request IP is unavailable', () => {
    assert.equal(
      getRequestIpForDisplay('192.0.2.10', undefined, true),
      '192.0.2.10'
    )
  })
})
