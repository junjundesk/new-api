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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Controller, useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { z } from 'zod'

import { Button } from '@/components/ui/button'
import {
  Field,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'

import { FormNavigationGuard } from '../../components/form-navigation-guard'
import {
  SettingsPageActionsPortal,
  SettingsPageFormActions,
} from '../../components/settings-page-context'
import { backupApi, backupKeys, type BackupConfig } from './api'

export function BackupForm(props: {
  config: BackupConfig
  busy: boolean
  restoring: boolean
  onRun: () => void
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const saved = props.config
  const ready = saved.has_password && !saved.needs_resave && !props.restoring
  const scheduleError = t(
    'Use 0 for daily backups or an interval of 1–168 hours.'
  )
  const keepError = t('Keep between 1 and 365 automatic backups.')
  const schema = z
    .object({
      endpoint: z
        .string()
        .trim()
        .url(t('Enter a valid HTTPS WebDAV URL.'))
        .startsWith('https://', t('Enter a valid HTTPS WebDAV URL.')),
      directory: z
        .string()
        .trim()
        .regex(/[^/]/, t('Enter a backup directory below the WebDAV root.')),
      username: z.string().trim().min(1, t('Username is required')),
      password: z.string(),
      enabled: z.boolean(),
      include_logs: z.boolean(),
      notify_failure: z.boolean(),
      interval_hours: z
        .number({ error: scheduleError })
        .int(scheduleError)
        .min(0, scheduleError)
        .max(168, scheduleError),
      daily_time: z
        .string()
        .regex(
          /^([01]\d|2[0-3]):[0-5]\d$/,
          t('Enter the backup time in HH:MM format.')
        ),
      keep: z
        .number({ error: keepError })
        .int(keepError)
        .min(1, keepError)
        .max(365, keepError),
    })
    .refine(
      (v) =>
        v.password !== '' ||
        (saved.has_password &&
          v.endpoint === saved.settings.endpoint &&
          v.username === saved.settings.username),
      {
        path: ['password'],
        message: t('Enter the WebDAV password for this server and account.'),
      }
    )
  const defaults = { ...saved.settings, password: '' }
  const form = useForm<z.infer<typeof schema>>({
    resolver: zodResolver(schema),
    defaultValues: defaults,
  })
  const { errors, isDirty } = form.formState
  const hours = useWatch({ control: form.control, name: 'interval_hours' })
  const action = useMutation({
    // Keep secrets in the form, not in React Query's stored mutation variables.
    mutationFn: (kind: 'test' | 'save') =>
      backupApi[kind](schema.parse(form.getValues())),
    onSuccess: async (_, kind) => {
      if (kind === 'test') {
        toast.success(t('WebDAV read, write, move and delete checks passed.'))
        return
      }
      form.reset({ ...schema.parse(form.getValues()), password: '' })
      await client.invalidateQueries({ queryKey: backupKeys.all })
      toast.success(t('Backup settings saved'))
    },
    onError: (err) => toast.error(err.message),
  })
  const save = form.handleSubmit(() => action.mutate('save'))
  const fields = [
    {
      name: 'endpoint',
      label: t('WebDAV URL'),
      type: 'url',
      placeholder: 'https://example.com/dav/',
    },
    {
      name: 'directory',
      label: t('Remote directory'),
      type: 'text',
      placeholder: '/new-api-backup/',
    },
    { name: 'username', label: t('Username'), type: 'text', placeholder: '' },
    {
      name: 'password',
      label: t('WebDAV password'),
      type: 'password',
      placeholder: saved.has_password
        ? t('Leave blank to keep the current password')
        : '',
    },
  ] as const
  const switches = [
    { name: 'enabled', label: t('Automatic backups') },
    {
      name: 'notify_failure',
      label: t('Notify the root administrator on failure'),
    },
    ...(saved.separate_logs && saved.log_database !== 'clickhouse'
      ? [
          {
            name: 'include_logs' as const,
            label: t('Include independent log database ({{database}})', {
              database: saved.log_database,
            }),
          },
        ]
      : []),
  ] as const
  return (
    <form className='flex flex-col gap-5' noValidate onSubmit={save}>
      <FormNavigationGuard when={isDirty} />
      <SettingsPageActionsPortal>
        <Button
          type='button'
          size='sm'
          variant='outline'
          onClick={props.onRun}
          disabled={!ready || isDirty || props.busy || action.isPending}
        >
          {props.busy ? t('Backing up…') : t('Back up now')}
        </Button>
      </SettingsPageActionsPortal>
      <SettingsPageFormActions
        onSave={() => void save()}
        onReset={() => form.reset(defaults)}
        isSaving={action.isPending && action.variables === 'save'}
        isResetDisabled={!isDirty || action.isPending}
        isSaveDisabled={
          (!isDirty && !saved.needs_resave) ||
          action.isPending ||
          props.restoring
        }
      />
      <FieldSet disabled={action.isPending || props.restoring}>
        <FieldLegend>{t('WebDAV connection')}</FieldLegend>
        <FieldGroup className='grid gap-4 md:grid-cols-2'>
          {fields.map((field) => (
            <Field key={field.name} data-invalid={!!errors[field.name]}>
              <FieldLabel htmlFor={`backup-${field.name}`}>
                {field.label}
              </FieldLabel>
              <Input
                {...form.register(field.name)}
                id={`backup-${field.name}`}
                type={field.type}
                placeholder={field.placeholder}
                autoComplete={
                  field.name === 'password' ? 'new-password' : 'off'
                }
                aria-invalid={!!errors[field.name]}
              />
              <FieldError errors={[errors[field.name]]} />
            </Field>
          ))}
        </FieldGroup>
        <Button
          className='self-start'
          type='button'
          variant='outline'
          disabled={action.isPending}
          onClick={form.handleSubmit(() => action.mutate('test'))}
        >
          {action.isPending && action.variables === 'test'
            ? t('Testing...')
            : t('Test connection')}
        </Button>
      </FieldSet>
      <FieldSet disabled={action.isPending || props.restoring}>
        <FieldLegend>{t('Backup policy')}</FieldLegend>
        <FieldGroup className='gap-3'>
          {switches.map((item) => (
            <Controller
              key={item.name}
              name={item.name}
              control={form.control}
              render={({ field }) => (
                <Field orientation='horizontal'>
                  <FieldLabel
                    className='flex-1'
                    htmlFor={`backup-${item.name}`}
                  >
                    {item.label}
                  </FieldLabel>
                  <Switch
                    id={`backup-${item.name}`}
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                </Field>
              )}
            />
          ))}
          {saved.separate_logs && saved.log_database === 'clickhouse' && (
            <p className='text-muted-foreground text-sm'>
              {t('The independent ClickHouse log database is not included.')}
            </p>
          )}
          <FieldGroup className='grid gap-4 md:grid-cols-3'>
            <Field data-invalid={!!errors.interval_hours}>
              <FieldLabel htmlFor='backup-interval'>
                {t('Interval in hours (0 = daily)')}
              </FieldLabel>
              <Input
                id='backup-interval'
                type='number'
                min={0}
                max={168}
                {...form.register('interval_hours', { valueAsNumber: true })}
                aria-invalid={!!errors.interval_hours}
              />
              <FieldError errors={[errors.interval_hours]} />
            </Field>
            <Field data-invalid={!!errors.daily_time}>
              <FieldLabel htmlFor='backup-time'>
                {t('Daily time ({{zone}})', { zone: saved.timezone })}
              </FieldLabel>
              <Input
                id='backup-time'
                type='time'
                readOnly={hours > 0}
                {...form.register('daily_time')}
                aria-invalid={!!errors.daily_time}
              />
              <FieldError errors={[errors.daily_time]} />
            </Field>
            <Field data-invalid={!!errors.keep}>
              <FieldLabel htmlFor='backup-keep'>
                {t('Automatic backups to keep')}
              </FieldLabel>
              <Input
                id='backup-keep'
                type='number'
                min={1}
                max={365}
                {...form.register('keep', { valueAsNumber: true })}
                aria-invalid={!!errors.keep}
              />
              <FieldError errors={[errors.keep]} />
            </Field>
          </FieldGroup>
          <p className='text-muted-foreground text-xs'>
            {t(
              'Only older automatic backups are removed after a successful upload. Manual backups are kept until you delete them.'
            )}
          </p>
        </FieldGroup>
      </FieldSet>
    </form>
  )
}
