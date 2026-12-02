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
import { api } from '@/lib/api'

const endpoint = '/api/channel/external-keys'

export interface ExternalKey {
  id: number
  name: string
  username: string
  channel_id: number
  channel_name: string
  allow_disabled: boolean
  can_reveal: boolean
  status: number
  created_time: number
}

type Reply<T> = { success: boolean; message?: string; data: T }

export async function listExternalKeys(page: number, pageSize: number) {
  const { data } = await api.get<
    Reply<{ items: ExternalKey[]; total: number }>
  >(endpoint, { params: { p: page, page_size: pageSize } })
  if (!data.success) throw new Error(data.message)
  return data.data
}

export async function issueExternalKey(binding: {
  channel_id: number
  name: string
  allow_disabled: boolean
}) {
  const { data } = await api.post<Reply<{ key: string }>>(endpoint, binding, {
    skipBusinessError: true,
  })
  if (!data.success || !data.data?.key) throw new Error(data.message)
  return data.data.key
}

export async function revealExternalKey(id: number) {
  const { data } = await api.post<Reply<{ key: string }>>(
    `${endpoint}/${id}/reveal`,
    undefined,
    { skipBusinessError: true }
  )
  if (!data.success || !data.data?.key) throw new Error(data.message)
  return data.data.key
}

export async function revokeExternalKey(id: number) {
  const { data } = await api.delete<Reply<null>>(`${endpoint}/${id}`)
  if (!data.success) throw new Error(data.message)
}
