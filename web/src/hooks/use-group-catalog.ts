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
import { useQuery } from '@tanstack/react-query'
import { useMemo } from 'react'

import { getGroups } from '@/features/users/api'
import { getUserGroups } from '@/lib/api'

// Share the original API responses with the channel and API key editors.
export function useGroupCatalog(scope: 'all' | 'self') {
  const { data: configured } = useQuery({
    queryKey: ['groups'],
    queryFn: getGroups,
    enabled: scope === 'all',
  })
  const { data: usable } = useQuery({
    queryKey: ['user-groups'],
    queryFn: getUserGroups,
    enabled: scope === 'self',
  })

  return useMemo(() => {
    if (scope === 'all') {
      return { groups: configured?.data, ratios: configured?.ratios }
    }
    const groups = usable?.data
    const ratios = Object.fromEntries(
      Object.entries(groups ?? {}).map(([name, info]) => [name, info.ratio])
    )
    return { groups, ratios }
  }, [scope, configured, usable])
}
