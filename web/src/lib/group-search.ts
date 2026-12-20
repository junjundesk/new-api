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
import { defaultFilter } from 'cmdk'

import { formatGroupOptionLabel } from './format'

type SearchableGroup = {
  value: string
  label: string
  ratio?: number | string | null
  desc?: string
  description?: string
}

export function filterGroups<T extends SearchableGroup>(
  groups: T[],
  search: string
): T[] {
  const query = search.trim().toLowerCase()
  if (!query) return groups
  return groups.filter(
    (group) =>
      group.value.toLowerCase().includes(query) ||
      formatGroupOptionLabel(group.label, group.ratio)
        .toLowerCase()
        .includes(query) ||
      group.desc?.toLowerCase().includes(query) ||
      group.description?.toLowerCase().includes(query)
  )
}

// Keep the command menu's fuzzy name search, but don't let 0.3 match 0.03x.
export function groupCommandFilter(label: string, search: string): number {
  const query = search.trim().toLowerCase()
  if (/^[\d.]+x?$/.test(query)) {
    return label.toLowerCase().includes(query) ? 1 : 0
  }
  return defaultFilter(label, query)
}
