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
import { useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Field, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import {
  SecureVerificationDialog,
  useSecureVerification,
} from '@/features/auth/secure-verification'
import { formatTimestampToDate } from '@/lib/format'

import {
  backupApi,
  backupKeys,
  type BackupFile,
  type BackupStatus,
} from './api'

export type BackupAction = { kind: 'restore' | 'delete'; file: BackupFile }

export function BackupActionDialog(props: {
  action: BackupAction
  close: () => void
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const [confirm, setConfirm] = useState(true)
  const [phrase, setPhrase] = useState('')
  const [checking, setChecking] = useState(false)
  const restore = props.action.kind === 'restore'
  const file = props.action.file
  const date = formatTimestampToDate(file.created_at)
  const verification = useSecureVerification({
    onSuccess: () => {
      props.close()
      if (restore) {
        toast.success(
          t('Restore queued. The service will restart after validation.')
        )
        void client.invalidateQueries({ queryKey: backupKeys.status })
        return
      }
      toast.success(t('Backup deleted'))
      void client.invalidateQueries({ queryKey: backupKeys.files })
    },
  })
  const description = restore
    ? t(
        'The main database will return to {{date}}. Later changes to balances, orders, channels and API keys will be lost.',
        { date }
      )
    : t('The remote backup from {{date}} will be permanently deleted.', {
        date,
      })
  return (
    <>
      <ConfirmDialog
        open={confirm}
        onOpenChange={(open) => {
          if (!open) props.close()
        }}
        destructive
        title={
          restore
            ? t('Overwrite the current database?')
            : t('Delete this backup?')
        }
        confirmText={restore ? t('Continue to verification') : t('Delete')}
        desc={description}
        isLoading={checking}
        disabled={restore && phrase !== 'RESTORE'}
        handleConfirm={async () => {
          if (checking || (restore && phrase !== 'RESTORE')) return
          setChecking(true)
          try {
            const started = await verification.startVerification(
              async (proof) => {
                if (!restore) return backupApi.remove(file, proof)
                const task = await backupApi.restore(file, phrase, proof)
                client.setQueryData<BackupStatus>(
                  backupKeys.status,
                  (current) =>
                    current ? { ...current, restore: task } : current
                )
              },
              {
                scope: restore ? 'backup.restore' : 'backup.delete',
                title: t('Security verification'),
                description: restore
                  ? t(
                      'Confirm your identity to restore the backup from {{date}}.',
                      { date }
                    )
                  : t('Confirm your identity to delete this backup.'),
              }
            )
            if (started) setConfirm(false)
          } finally {
            setChecking(false)
          }
        }}
      >
        {restore && (
          <>
            <p className='text-muted-foreground text-sm'>
              {t(
                'A local copy is saved before switching. Independent logs and current WebDAV settings are kept. All sessions and personal management tokens will be revoked.'
              )}
            </p>
            <p className='text-muted-foreground text-sm'>
              {t(
                'The service will briefly stop accepting requests. Sign in again with the administrator account from this backup.'
              )}
            </p>
            <code className='text-muted-foreground text-xs break-all'>
              SHA-256: {file.sha256}
            </code>
            <Field>
              <FieldLabel htmlFor='backup-restore-confirm'>
                {t('Type RESTORE to confirm')}
              </FieldLabel>
              <Input
                id='backup-restore-confirm'
                autoComplete='off'
                spellCheck={false}
                value={phrase}
                onChange={(event) => setPhrase(event.target.value)}
              />
            </Field>
          </>
        )}
      </ConfirmDialog>
      <SecureVerificationDialog
        open={verification.open}
        onOpenChange={(open) => {
          if (!open) props.close()
        }}
        methods={verification.methods}
        state={verification.state}
        onCodeChange={verification.setCode}
        onMethodChange={verification.switchMethod}
        onCancel={props.close}
        onVerify={async (method, code) => {
          try {
            await verification.executeVerification(method, code)
          } catch {
            /* The verification hook displays the error. */
          }
        }}
      />
    </>
  )
}
