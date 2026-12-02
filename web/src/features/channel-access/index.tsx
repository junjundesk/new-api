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
import { getRouteApi, Link } from '@tanstack/react-router'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { SectionPageLayout } from '@/components/layout'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { API_KEY_STATUS } from '@/features/keys/constants'
import {
  ADMIN_PERMISSION_ACTIONS,
  ADMIN_PERMISSION_RESOURCES,
  hasPermission,
} from '@/lib/admin-permissions'
import { formatTimestamp } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

import { listExternalKeys, revokeExternalKey, type ExternalKey } from './api'
import { RevealExternalKey } from './components/external-key-dialog'
import { IssueKeyDialog } from './components/issue-key-dialog'

const route = getRouteApi('/_authenticated/channel-access')
const pageSize = 20

export function ChannelAccess() {
  const { t } = useTranslation()
  const { channelId } = route.useSearch()
  const navigate = route.useNavigate()
  const user = useAuthStore((s) => s.auth.user)
  const canIssue = hasPermission(
    user,
    ADMIN_PERMISSION_RESOURCES.CHANNEL,
    ADMIN_PERMISSION_ACTIONS.OPERATE
  )
  const [page, setPage] = useState(1)
  const [createOpen, setCreateOpen] = useState(false)
  const [revoke, setRevoke] = useState<ExternalKey | null>(null)
  const client = useQueryClient()
  const list = useQuery({
    queryKey: ['external-channel-keys', user?.id, page],
    queryFn: () => listExternalKeys(page, pageSize),
  })
  const revocation = useMutation({
    mutationFn: revokeExternalKey,
    onSuccess: () => {
      setRevoke(null)
      void client.invalidateQueries({ queryKey: ['external-channel-keys'] })
    },
  })
  const closeCreate = () => {
    setCreateOpen(false)
    if (channelId) void navigate({ search: {}, replace: true })
  }
  const rows = list.data?.items ?? []

  return (
    <>
      <SectionPageLayout>
        <SectionPageLayout.Title>
          {t('External channel access')}
        </SectionPageLayout.Title>
        <SectionPageLayout.Actions>
          <Button
            variant='outline'
            size='sm'
            render={
              <Link
                to='/usage-logs/$section'
                params={{ section: 'external' }}
              />
            }
          >
            {t('External access logs')}
          </Button>
          {canIssue && (
            <Button size='sm' onClick={() => setCreateOpen(true)}>
              {t('Issue external key')}
            </Button>
          )}
        </SectionPageLayout.Actions>
        <SectionPageLayout.Content>
          <p className='text-muted-foreground mb-4 text-sm'>
            {t(
              'Each external key can call models on one channel. Personal keys and their logs stay separate.'
            )}
          </p>
          {list.isPending && <p role='status'>{t('Loading...')}</p>}
          {list.isError && (
            <p role='alert'>{t('Failed to load external keys')}</p>
          )}
          {list.isSuccess && !rows.length && (
            <p className='text-muted-foreground py-8 text-center'>
              {t('No external keys yet')}
            </p>
          )}
          {rows.length > 0 && (
            <Table aria-label={t('External channel access')}>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('Key name')}</TableHead>
                  <TableHead>{t('Bound channel')}</TableHead>
                  <TableHead>{t('Issued by')}</TableHead>
                  <TableHead>{t('Created At')}</TableHead>
                  <TableHead>{t('Status')}</TableHead>
                  <TableHead>{t('Actions')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows.map((key) => (
                  <TableRow key={key.id}>
                    <TableCell>
                      #{key.id} · {key.name}
                    </TableCell>
                    <TableCell>
                      <div>
                        #{key.channel_id} ·{' '}
                        {key.channel_name || t('Deleted channel')}
                      </div>
                      {key.allow_disabled && (
                        <span className='text-muted-foreground text-xs'>
                          {t('Allow calls while manually disabled')}
                        </span>
                      )}
                    </TableCell>
                    <TableCell>{key.username}</TableCell>
                    <TableCell>{formatTimestamp(key.created_time)}</TableCell>
                    <TableCell>
                      <Badge variant='outline'>
                        {key.status === API_KEY_STATUS.ENABLED
                          ? t('Active')
                          : t('Revoked')}
                      </Badge>
                    </TableCell>
                    <TableCell>
                      <div className='flex gap-2'>
                        <Button
                          size='sm'
                          variant='outline'
                          render={
                            <Link
                              to='/usage-logs/$section'
                              params={{ section: 'external' }}
                              search={{ externalKeyId: key.id }}
                            />
                          }
                        >
                          {t('View logs')}
                        </Button>
                        {canIssue &&
                          key.can_reveal &&
                          key.status === API_KEY_STATUS.ENABLED && (
                            <RevealExternalKey id={key.id} name={key.name} />
                          )}
                        {canIssue && key.status === API_KEY_STATUS.ENABLED && (
                          <Button
                            variant='destructive'
                            size='sm'
                            onClick={() => {
                              revocation.reset()
                              setRevoke(key)
                            }}
                          >
                            {t('Revoke')}
                          </Button>
                        )}
                      </div>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
          {(page > 1 || (list.data?.total ?? 0) > pageSize) && (
            <div className='mt-4 flex justify-end gap-2'>
              <Button
                variant='outline'
                size='sm'
                disabled={page === 1}
                onClick={() => setPage(page - 1)}
              >
                {t('Previous')}
              </Button>
              <Button
                variant='outline'
                size='sm'
                disabled={page * pageSize >= (list.data?.total ?? 0)}
                onClick={() => setPage(page + 1)}
              >
                {t('Next')}
              </Button>
            </div>
          )}
        </SectionPageLayout.Content>
      </SectionPageLayout>
      {canIssue && (createOpen || channelId) && (
        <IssueKeyDialog
          channelId={channelId}
          onClose={closeCreate}
          onIssued={() => {
            setPage(1)
            void client.invalidateQueries({
              queryKey: ['external-channel-keys'],
            })
          }}
        />
      )}
      {revoke && (
        <ConfirmDialog
          open
          destructive
          onOpenChange={(open) => {
            if (!open && !revocation.isPending) setRevoke(null)
          }}
          title={t('Revoke external key?')}
          desc={t(
            'New calls with {{name}} will be rejected. Its logs will remain available.',
            { name: revoke.name }
          )}
          confirmText={t('Revoke')}
          handleConfirm={() => revocation.mutate(revoke.id)}
          isLoading={revocation.isPending}
        />
      )}
    </>
  )
}
