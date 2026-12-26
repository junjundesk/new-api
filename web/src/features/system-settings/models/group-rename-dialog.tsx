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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

import type { GroupRenameImpact, GroupRenameRequest } from '../types'
import { isRenameableGroup } from './use-group-rename'

type GroupRenameDialogProps = {
  repair: boolean
  savedNames: string[]
  request?: GroupRenameRequest
  preview?: GroupRenameImpact
  error?: string
  pending: boolean
  onClose: () => void
  onSubmit: (request: GroupRenameRequest) => void
}

export function GroupRenameDialog(props: GroupRenameDialogProps) {
  const { t } = useTranslation()
  const [previous, setPrevious] = useState('')
  const [target, setTarget] = useState<string | null>(null)
  const source = previous.trim()
  const invalidSource =
    source !== '' &&
    (!isRenameableGroup(source) || props.savedNames.includes(source))
  const targets = props.savedNames.filter((name) =>
    isRenameableGroup(name, true)
  )
  const preview = props.preview
  const canPreview =
    !props.repair ||
    (!!source && !invalidSource && !!target && targets.includes(target))
  const editing = props.repair && !preview

  function submit() {
    if (props.pending) return
    if (preview && props.request) {
      props.onSubmit({ ...props.request, preview_id: preview.preview_id })
      return
    }
    if (!canPreview) return
    if (props.repair && target) {
      props.onSubmit({
        repair: true,
        renames: [{ old_group: source, new_group: target }],
      })
    } else if (props.request) {
      const retry = { ...props.request }
      delete retry.preview_id
      props.onSubmit(retry)
    }
  }

  const counts = preview
    ? ([
        [t('Channels'), preview.channels],
        [t('API keys'), preview.tokens],
        [t('Group chains'), preview.chains],
        [t('Affected users'), preview.users],
        [t('Subscriptions'), preview.subscriptions],
        [t('Activity records'), preview.activities],
      ] as const)
    : []
  let action = preview ? t('Confirm and sync') : t('Preview')
  if (props.pending) {
    action = props.request?.preview_id ? t('Saving...') : t('Loading...')
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      showCloseButton={!props.pending}
      title={
        editing
          ? t('Repair historical group bindings')
          : t('Review group changes')
      }
      description={
        props.repair
          ? t(
              'Only repair bindings for a group that was renamed. Check the target group’s permissions and pricing before continuing.'
            )
          : t(
              'Confirm to save all group edits and update the affected bindings. Existing API keys will not be replaced.'
            )
      }
      contentClassName='sm:max-w-lg'
      bodyClassName='flex flex-col gap-4'
      footer={
        <>
          <Button
            variant='outline'
            disabled={props.pending}
            onClick={props.onClose}
          >
            {t('Cancel')}
          </Button>
          <Button
            disabled={props.pending || (!preview && !canPreview)}
            onClick={submit}
          >
            {action}
          </Button>
        </>
      }
    >
      {editing ? (
        <FieldGroup>
          <Field data-invalid={invalidSource} data-disabled={props.pending}>
            <FieldLabel htmlFor='group-repair-source'>
              {t('Previous group name')}
            </FieldLabel>
            <Input
              id='group-repair-source'
              disabled={props.pending}
              value={previous}
              onChange={(e) => setPrevious(e.target.value)}
              aria-invalid={invalidSource}
              aria-describedby={
                invalidSource ? 'group-repair-error' : undefined
              }
            />
            {invalidSource && (
              <FieldDescription id='group-repair-error'>
                {t(
                  'Enter a valid, non-reserved group name that is no longer in use.'
                )}
              </FieldDescription>
            )}
          </Field>
          <Field data-disabled={props.pending}>
            <FieldLabel htmlFor='group-repair-target'>
              {t('Target group')}
            </FieldLabel>
            <Select
              items={[
                { value: null, label: t('Select a group') },
                ...targets.map((name) => ({ value: name, label: name })),
              ]}
              value={target}
              onValueChange={setTarget}
              disabled={props.pending}
            >
              <SelectTrigger id='group-repair-target' className='w-full'>
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false}>
                <SelectGroup>
                  {targets.map((name) => (
                    <SelectItem key={name} value={name}>
                      {name}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
            {targets.length === 0 && (
              <FieldDescription>
                {t('No eligible target groups.')}
              </FieldDescription>
            )}
          </Field>
        </FieldGroup>
      ) : (
        <ul className='flex flex-col gap-2 text-sm'>
          {props.request?.renames.map((pair) => (
            <li
              key={pair.old_group}
              className='grid grid-cols-[1fr_auto_1fr] items-center gap-3 break-all'
            >
              <span className='text-muted-foreground'>{pair.old_group}</span>
              <span>→</span>
              <strong>{pair.new_group}</strong>
            </li>
          ))}
        </ul>
      )}
      {preview && (
        <dl className='grid grid-cols-2 gap-2 sm:grid-cols-3'>
          {counts.map(([name, count]) => (
            <div key={name} className='bg-muted rounded-lg p-3'>
              <dt className='text-muted-foreground text-xs'>{name}</dt>
              <dd className='text-lg font-medium tabular-nums'>{count}</dd>
            </div>
          ))}
        </dl>
      )}
      {props.error && (
        <Alert variant='destructive'>
          <AlertDescription>{props.error}</AlertDescription>
        </Alert>
      )}
    </Dialog>
  )
}
