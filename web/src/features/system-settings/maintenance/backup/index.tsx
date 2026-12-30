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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Progress } from '@/components/ui/progress'
import { Separator } from '@/components/ui/separator'
import { formatTimestampToDate } from '@/lib/format'

import { SettingsSection } from '../../components/settings-section'
import { backupApi, backupKeys } from './api'
import { BackupFiles } from './backup-files'
import { BackupForm } from './backup-form'

export default function BackupSection() {
  const { t } = useTranslation()
  const client = useQueryClient()
  const config = useQuery({
    queryKey: backupKeys.config,
    queryFn: backupApi.config,
    retry: false,
  })
  const status = useQuery({
    queryKey: backupKeys.status,
    queryFn: backupApi.status,
    retry: false,
    refetchInterval: (query) => {
      const current = query.state.data?.latest?.status
      const restore = query.state.data?.restore?.status
      return current === 'pending' ||
        current === 'running' ||
        restore === 'running' ||
        restore === 'pending'
        ? 2000
        : 30000
    },
  })
  const run = useMutation({
    mutationFn: backupApi.run,
    onSuccess: ({ created }) => {
      toast.success(
        created ? t('Backup queued') : t('A backup is already in progress')
      )
      return client.invalidateQueries({ queryKey: backupKeys.status })
    },
    onError: (err) => toast.error(err.message),
  })
  if (config.isPending) {
    return (
      <p className='text-muted-foreground text-sm'>
        {t('Loading settings...')}
      </p>
    )
  }
  if (!config.data) {
    return (
      <Alert variant='destructive'>
        <AlertDescription>
          {config.error?.message}
          <Button variant='outline' onClick={() => void config.refetch()}>
            {t('Retry')}
          </Button>
        </AlertDescription>
      </Alert>
    )
  }
  const saved = config.data
  const restore = status.data?.restore
  const restoring =
    restore?.status === 'pending' || restore?.status === 'running'
  const task = status.data?.latest
  const busy = task?.status === 'pending' || task?.status === 'running'
  return (
    <SettingsSection title={t('Data backup')}>
      <div className='flex flex-wrap items-center justify-between gap-3'>
        <div className='flex flex-wrap items-center gap-2'>
          <h3 className='font-semibold'>{t('WebDAV backup')}</h3>
          <Badge variant='secondary'>{saved.database}</Badge>
          <Badge variant='outline'>
            {saved.settings.enabled && !saved.needs_resave
              ? t('Automatic backups on')
              : t('Automatic backups off')}
          </Badge>
        </div>
      </div>
      <dl className='bg-muted/20 grid gap-3 rounded-xl border p-4 text-sm sm:grid-cols-2'>
        <div>
          <dt className='text-muted-foreground'>
            {t('Last successful backup')}
          </dt>
          <dd className='mt-1 font-medium tabular-nums'>
            {formatTimestampToDate(status.data?.last_success_at)}
          </dd>
        </div>
        <div>
          <dt className='text-muted-foreground'>
            {t('Next automatic backup')}
          </dt>
          <dd className='mt-1 font-medium tabular-nums'>
            {formatTimestampToDate(status.data?.next_run_at)}
          </dd>
        </div>
      </dl>
      {busy && (
        <div className='flex items-center gap-3 text-sm' role='status'>
          <Progress
            aria-label={t('Backup progress')}
            value={task.state?.progress ?? 0}
          />
          <span>{task.state?.progress ?? 0}%</span>
        </div>
      )}
      {restore && (
        <Alert
          variant={restore.status === 'failed' ? 'destructive' : 'default'}
        >
          <AlertDescription>
            <strong>
              {t('Database restore')} ·{' '}
              {formatTimestampToDate(restore.updated_at)}
            </strong>
            {restoring && (
              <div role='status' className='flex flex-col gap-2'>
                <span>
                  {t(
                    'Checking the backup and preparing to restart. Sign in again when the service returns.'
                  )}
                </span>
                <Progress
                  aria-label={t('Restore progress')}
                  value={restore.state?.progress ?? 0}
                />
              </div>
            )}
            {restore.status === 'failed' && (
              <p>
                {t('Restore failed: {{reason}}', { reason: restore.error })}
              </p>
            )}
            {restore.status === 'succeeded' && restore.result && (
              <p className='break-all'>
                {t(
                  'Database restored. The previous database is saved in {{folder}} beside the main database.',
                  { folder: restore.result.safety_copy }
                )}
              </p>
            )}
          </AlertDescription>
        </Alert>
      )}
      {status.error && !restoring && (
        <p role='alert' className='text-destructive text-sm'>
          {status.error.message}
        </p>
      )}
      {task?.error && (
        <Alert variant='destructive'>
          <AlertDescription>
            {t('Last backup failed: {{reason}}', { reason: task.error })}
          </AlertDescription>
        </Alert>
      )}
      {task?.result?.warning && (
        <Alert>
          <AlertDescription>
            {t('Backup saved, but cleanup failed: {{reason}}', {
              reason: task.result.warning,
            })}
          </AlertDescription>
        </Alert>
      )}
      <Alert>
        <AlertDescription>
          <p>
            {t(
              'Backups are not encrypted. They contain account data and API keys. Use a private WebDAV directory.'
            )}
          </p>
          {saved.needs_resave && (
            <p>
              {t(
                'Backups are paused. Save your settings once to switch to .tar.gz backups.'
              )}
            </p>
          )}
        </AlertDescription>
      </Alert>
      <BackupForm
        config={saved}
        busy={busy || run.isPending}
        restoring={restoring}
        onRun={() => run.mutate()}
      />
      <Separator />
      {saved.has_password && (
        <BackupFiles
          lastSuccess={status.data?.last_success_at ?? 0}
          busy={busy || restoring || run.isPending}
          restoreUnavailable={saved.restore_unavailable}
        />
      )}
      <p className='text-muted-foreground text-xs'>
        {t(
          'Extract the .tar.gz file to restore your database. Environment files and Redis are not included.'
        )}
      </p>
    </SettingsSection>
  )
}
