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
import { zodResolver } from '@hookform/resolvers/zod'
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Controller, useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'
import { getChannels, searchChannels } from '@/features/channels/api'
import {
  CHANNEL_STATUS,
  CHANNEL_STATUS_LABELS,
} from '@/features/channels/constants'
import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'
import { useDebounce } from '@/hooks/use-debounce'

import { issueExternalKey } from '../api'

const schema = z.object({
  name: z
    .string()
    .trim()
    .regex(/^[\p{L}\p{N} _.()[\]@#+-]+$/u)
    .refine((name) => new TextEncoder().encode(name).length <= 50),
  channel_id: z.number().int().positive(),
  allow_disabled: z.boolean(),
})

interface Props {
  channelId?: number
  onClose: () => void
  onIssued: () => void
}

export function IssueKeyDialog(props: Props) {
  const { t } = useTranslation()
  const [search, setSearch] = useState('')
  const keyword = useDebounce(search.trim(), 250)
  // Keep the one-time secret inside this dialog, never in query/persistent state.
  const [secret, setSecret] = useState('')
  const { copyToClipboard } = useCopyToClipboard()
  const form = useForm<z.infer<typeof schema>>({
    resolver: zodResolver(schema),
    defaultValues: {
      name: '',
      channel_id: props.channelId ?? 0,
      allow_disabled: false,
    },
  })
  const channels = useQuery({
    queryKey: ['external-key-channel-options', keyword],
    queryFn: async () => {
      const params = { page_size: 50, id_sort: true }
      const response = keyword
        ? await searchChannels({ ...params, keyword })
        : await getChannels(params)
      if (!response.success) throw new Error(response.message)
      return response.data?.items ?? []
    },
    enabled: !secret,
  })
  const { errors, isSubmitting } = form.formState
  const submit = form.handleSubmit(async (values) => {
    try {
      const key = await issueExternalKey(values)
      setSecret(key)
      props.onIssued()
    } catch (error) {
      form.setError('root', {
        message:
          error instanceof Error && error.message
            ? error.message
            : t('Request failed'),
      })
    }
  })

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !isSubmitting) props.onClose()
      }}
      title={t('Issue external key')}
      description={
        secret
          ? t('Copy this key now. It cannot be shown again.')
          : t(
              'Usage is billed to your account and recorded in external access logs.'
            )
      }
    >
      {secret ? (
        <div className='space-y-3'>
          <Label htmlFor='issued-key'>{t('External key')}</Label>
          <Input
            id='issued-key'
            readOnly
            value={secret}
            className='font-mono'
            onFocus={(e) => e.target.select()}
          />
          <p className='text-muted-foreground text-sm'>
            {t(
              'Use this key with the same API base URL as your personal keys.'
            )}
          </p>
          <div className='flex justify-end gap-2'>
            <Button variant='outline' onClick={props.onClose}>
              {t('Close')}
            </Button>
            <Button onClick={() => void copyToClipboard(secret)}>
              {t('Copy Key')}
            </Button>
          </div>
        </div>
      ) : (
        <form onSubmit={submit} className='space-y-4' noValidate>
          <div className='grid gap-2'>
            <Label htmlFor='external-key-name'>{t('Key name')}</Label>
            <Input
              id='external-key-name'
              autoComplete='off'
              {...form.register('name')}
              aria-invalid={!!errors.name}
            />
            {errors.name && (
              <p role='alert' className='text-destructive text-sm'>
                {t('Enter a valid key name (up to 50 bytes).')}
              </p>
            )}
          </div>
          <div className='grid gap-2'>
            <Label htmlFor='external-channel'>{t('Bound channel')}</Label>
            <Input
              aria-label={t('Search channels')}
              placeholder={t('Search channels')}
              value={search}
              onChange={(e) => {
                setSearch(e.target.value)
                form.setValue('channel_id', 0)
              }}
            />
            <Controller
              control={form.control}
              name='channel_id'
              render={({ field }) => (
                <NativeSelect
                  id='external-channel'
                  className='w-full'
                  ref={field.ref}
                  value={field.value}
                  onBlur={field.onBlur}
                  onChange={(e) => field.onChange(Number(e.target.value))}
                  aria-invalid={!!errors.channel_id}
                >
                  <NativeSelectOption value={0}>
                    {t('Select a channel')}
                  </NativeSelectOption>
                  {field.value > 0 &&
                    !channels.data?.some(
                      (channel) => channel.id === field.value
                    ) && (
                      <NativeSelectOption value={field.value}>
                        #{field.value}
                      </NativeSelectOption>
                    )}
                  {channels.data?.map((channel) => (
                    <NativeSelectOption value={channel.id} key={channel.id}>
                      #{channel.id} · {channel.name}
                      {channel.status !== CHANNEL_STATUS.ENABLED &&
                        ` · ${t(CHANNEL_STATUS_LABELS[channel.status as keyof typeof CHANNEL_STATUS_LABELS] ?? 'Unknown')}`}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              )}
            />
            {errors.channel_id && (
              <p role='alert' className='text-destructive text-sm'>
                {t('Select a channel')}
              </p>
            )}
            {channels.isError && (
              <p role='alert' className='text-destructive text-sm'>
                {t('Failed to load channels')}
              </p>
            )}
          </div>
          <div className='space-y-2'>
            <div className='flex items-center gap-2'>
              <Controller
                name='allow_disabled'
                control={form.control}
                render={({ field }) => (
                  <Switch
                    id='external-allow-disabled'
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                )}
              />
              <Label htmlFor='external-allow-disabled'>
                {t('Allow calls while manually disabled')}
              </Label>
            </div>
            <p className='text-muted-foreground text-sm'>
              {t(
                'Disabled channels can be bound without enabling them. Automatically disabled channels never accept external calls.'
              )}
            </p>
          </div>
          {errors.root && (
            <p className='text-destructive text-sm' role='alert'>
              {errors.root.message}
            </p>
          )}
          <div className='flex justify-end gap-2'>
            <Button
              type='button'
              variant='outline'
              disabled={isSubmitting}
              onClick={props.onClose}
            >
              {t('Cancel')}
            </Button>
            <Button type='submit' disabled={isSubmitting}>
              {t('Issue external key')}
            </Button>
          </div>
        </form>
      )}
    </Dialog>
  )
}
