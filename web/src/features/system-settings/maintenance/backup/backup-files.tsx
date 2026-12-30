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
import { useMutation, useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { formatTimestampToDate } from '@/lib/format'

import { backupApi, backupKeys, type BackupFile } from './api'
import { BackupActionDialog, type BackupAction } from './backup-action-dialog'

export function BackupFiles(props: {
  lastSuccess: number
  busy: boolean
  restoreUnavailable: string
}) {
  const { t } = useTranslation()
  const [selected, setSelected] = useState<BackupAction | null>(null)
  const files = useQuery({
    queryKey: [...backupKeys.files, props.lastSuccess],
    queryFn: backupApi.files,
    retry: false,
  })
  const operation = useMutation({
    mutationFn: async (input: {
      file: BackupFile
      kind: 'verify' | 'download'
    }) => {
      if (input.kind === 'download') await backupApi.download(input.file)
      else await backupApi.verify(input.file)
    },
    onSuccess: (_, input) => {
      if (input.kind === 'verify') toast.success(t('Backup checksum verified'))
    },
    onError: (err) => toast.error(err.message),
  })
  return (
    <section className='flex min-w-0 flex-col gap-3'>
      <div className='flex items-center justify-between gap-3'>
        <h3 className='text-sm font-semibold'>
          {t('Remote backups')} {files.data && `(${files.data.length})`}
        </h3>
        <Button
          type='button'
          size='sm'
          variant='outline'
          disabled={files.isFetching}
          onClick={() => void files.refetch()}
        >
          {files.isFetching ? t('Refreshing...') : t('Refresh')}
        </Button>
      </div>
      {props.restoreUnavailable && (
        <p className='text-muted-foreground text-xs'>
          {props.restoreUnavailable === 'redis'
            ? t(
                'Online restore is disabled while Redis is enabled. Use offline recovery with a clean cache.'
              )
            : t(
                'Online restore requires a single Linux server with a writable SQLite database. Use offline recovery for other deployments.'
              )}
        </p>
      )}
      {files.error && (
        <p role='alert' className='text-destructive text-sm'>
          {files.error.message}
        </p>
      )}
      {files.data?.length === 0 && (
        <p className='text-muted-foreground text-sm'>
          {t('No backups for this site in the remote directory.')}
        </p>
      )}
      <ul className='divide-y'>
        {files.data?.map((file) => (
          <li
            key={file.name}
            className='flex flex-wrap items-center justify-between gap-3 py-3'
          >
            <div className='min-w-0 text-sm'>
              <div className='flex flex-wrap items-center gap-2'>
                <span className='font-medium tabular-nums'>
                  {formatTimestampToDate(file.created_at)}
                </span>
                <Badge variant='secondary'>
                  {file.manual ? t('Manual') : t('Automatic')}
                </Badge>
                {file.name.endsWith('.age') && (
                  <Badge variant='outline'>
                    {t('Legacy encrypted backup')}
                  </Badge>
                )}
                <span className='text-muted-foreground'>
                  {(file.size / 1048576).toFixed(2)} MiB
                </span>
              </div>
              <details className='text-muted-foreground mt-1 text-xs'>
                <summary className='cursor-pointer'>SHA-256</summary>
                <code className='break-all select-all'>{file.sha256}</code>
              </details>
            </div>
            <div className='flex flex-wrap gap-2'>
              <Button
                variant='outline'
                size='sm'
                disabled={operation.isPending}
                onClick={() => operation.mutate({ kind: 'verify', file })}
              >
                {t('Verify')}
              </Button>
              <Button
                variant='outline'
                size='sm'
                disabled={operation.isPending}
                onClick={() => operation.mutate({ kind: 'download', file })}
              >
                {t('Download')}
              </Button>
              <Button
                variant='outline'
                size='sm'
                disabled={
                  operation.isPending ||
                  props.busy ||
                  props.restoreUnavailable !== '' ||
                  file.name.endsWith('.age')
                }
                onClick={() => setSelected({ kind: 'restore', file })}
              >
                {t('Restore and overwrite')}
              </Button>
              <Button
                variant='destructive'
                size='sm'
                disabled={operation.isPending || props.busy}
                onClick={() => setSelected({ kind: 'delete', file })}
              >
                {t('Delete')}
              </Button>
            </div>
          </li>
        ))}
      </ul>
      {selected && (
        <BackupActionDialog action={selected} close={() => setSelected(null)} />
      )}
    </section>
  )
}
