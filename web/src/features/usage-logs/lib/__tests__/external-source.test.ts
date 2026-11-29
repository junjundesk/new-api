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

import { buildApiParams } from '../utils'

// The list and its quota/RPM/TPM badges share this query contract.
describe('log source filters', () => {
  const params = {
    page: 1,
    pageSize: 20,
    searchParams: { externalKeyId: 17, token: 'same name' },
  }
  it('keeps a per-key external view pinned to its ID alongside name filters', () => {
    expect(
      buildApiParams({ ...params, isExternal: true, isAdmin: true })
    ).toMatchObject({
      log_group: 'external',
      external_key_id: 17,
      token_name: 'same name',
    })
  })
  it.each([
    { isAdmin: true, isExternal: false },
    { isAdmin: false, isExternal: true },
  ])(
    'does not send external filters outside the admin external view: %o',
    (scope) => {
      const query = buildApiParams({ ...params, ...scope })
      expect(query.log_group).toBe('usage')
      expect(query).not.toHaveProperty('external_key_id')
    }
  )
})
