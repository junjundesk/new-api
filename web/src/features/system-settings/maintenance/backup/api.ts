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
import i18next from 'i18next'

import { api } from '@/lib/api'

import type { SystemTask } from '../../types'

export type BackupSettings = {
  endpoint: string
  directory: string
  username: string
  enabled: boolean
  daily_time: string
  interval_hours: number
  keep: number
  include_logs: boolean
  notify_failure: boolean
}

export type BackupConfig = {
  settings: BackupSettings
  has_password: boolean
  needs_resave: boolean
  restore_unavailable: string
  database: string
  log_database: string
  separate_logs: boolean
  timezone: string
}

export type BackupFile = {
  name: string
  size: number
  created_at: number
  sha256: string
  manual: boolean
}

type BackupTask = SystemTask<
  { manual: boolean },
  { progress: number },
  { file: BackupFile; warning?: string }
>

type RestoreTask = SystemTask<
  { name: string; operator_id: number },
  { progress: number },
  { safety_copy: string; name: string; version: string }
>

export type BackupStatus = {
  restore?: RestoreTask
  latest: BackupTask | null
  next_run_at: number
  last_success_at: number
}

type Response<T> = { success: boolean; data: T; message?: string }

export const backupKeys = {
  all: ['webdav-backup'],
  config: ['webdav-backup', 'config'],
  status: ['webdav-backup', 'status'],
  files: ['webdav-backup', 'files'],
} as const

async function request<T>(
  method: string,
  path: string,
  data?: (BackupSettings & { password: string }) | { confirm: string },
  proof?: string
): Promise<T> {
  const res = await api
    .request<Response<T>>({
      url: `/api/backup/${path}`,
      method,
      data,
      headers: proof ? { 'X-Security-Proof': proof } : undefined,
      skipBusinessError: true,
      skipErrorHandler: true,
    })
    .catch(() => {
      // Axios errors contain the original config, including credentials.
      throw new Error(
        i18next.t(
          'Backup request failed. Check your connection and permissions.'
        )
      )
    })
  if (!res.data.success) {
    throw new Error(res.data.message || i18next.t('Request failed'))
  }
  return res.data.data
}

export const backupApi = {
  config: () => request<BackupConfig>('GET', 'config'),
  status: () => request<BackupStatus>('GET', 'status'),
  files: () => request<BackupFile[]>('GET', 'files'),
  run: () => request<{ task: BackupTask; created: boolean }>('POST', 'run'),
  save: (data: BackupSettings & { password: string }) =>
    request<null>('PUT', 'config', data),
  test: (data: BackupSettings & { password: string }) =>
    request<null>('POST', 'test', data),
  verify: (file: BackupFile) =>
    request<null>('POST', `files/${encodeURIComponent(file.name)}/verify`),
  restore: (file: BackupFile, confirm: string, proof?: string) =>
    request<RestoreTask>(
      'POST',
      `files/${encodeURIComponent(file.name)}/restore`,
      { confirm },
      proof
    ),
  remove: (file: BackupFile, proof?: string) =>
    request<null>(
      'DELETE',
      `files/${encodeURIComponent(file.name)}`,
      undefined,
      proof
    ),
  async download(file: BackupFile) {
    const res = await api.get<Blob>(
      `/api/backup/files/${encodeURIComponent(file.name)}`,
      { responseType: 'blob', skipErrorHandler: true }
    )
    if (
      res.data.type !== 'application/octet-stream' ||
      res.data.size !== file.size
    ) {
      throw new Error(
        i18next.t(
          'Backup download failed or the size changed. Refresh the file list and try again.'
        )
      )
    }
    const url = URL.createObjectURL(res.data)
    const link = document.createElement('a')
    link.href = url
    link.download = file.name
    link.click()
    setTimeout(() => URL.revokeObjectURL(url), 60_000)
  },
}
