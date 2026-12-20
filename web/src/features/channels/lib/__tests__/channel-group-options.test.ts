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
import { describe, expect, test } from 'vitest'

import { buildGroupOptions } from '../channel-utils'

describe('channel group options', () => {
  test('deduplicates groups and appends known billing ratios', () => {
    expect(
      buildGroupOptions(['default', 'vip', 'auto', 'vip', ''], {
        default: 1,
        vip: 0.3,
      })
    ).toEqual([
      { label: 'default · 1x', value: 'default' },
      { label: 'vip · 0.3x', value: 'vip' },
      { label: 'auto', value: 'auto' },
    ])
  })

  test('keeps a small positive ratio distinct from a free group', () => {
    expect(
      buildGroupOptions(['trial', 'free'], { trial: 0.00001, free: 0 })
    ).toEqual([
      { label: 'trial · 0.00001x', value: 'trial' },
      { label: 'free · 0x', value: 'free' },
    ])
  })
})
