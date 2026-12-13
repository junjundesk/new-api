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
import { KeyRound } from 'lucide-react'
import type { ReactNode } from 'react'
import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import {
  SideDrawerSection,
  SideDrawerSectionHeader,
  sideDrawerSwitchItemClassName,
} from '@/components/drawer-layout'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'

import {
  supportsChannelFallback,
  type ChannelFormValues,
} from '../../../lib/channel-form'
import { getKeyPromptForType } from '../../../lib/channel-utils'

type ChannelApiAccessSectionProps = {
  children: ReactNode
  disabled: boolean
  hasSavedFallback: boolean
  canKeepCredential: boolean
}

export function ChannelApiAccessSection(props: ChannelApiAccessSectionProps) {
  const { t } = useTranslation()
  const form = useFormContext<ChannelFormValues>()
  const enabled = form.watch('fallback_enabled')
  const type = form.watch('type')
  const awsKeyType = form.watch('aws_key_type')
  const vertexKeyType = form.watch('vertex_key_type')
  const vertexJson = type === 41 && vertexKeyType === 'json'
  const fallbackSupported = supportsChannelFallback(type)
  let description = t(
    'For upstream HTTP failures before any output, retry with a separate URL and credential for the same provider. Requests use this channel’s settings and are billed to this channel.'
  )
  if (!fallbackSupported) {
    description = t('Fallback is unavailable for this channel type.')
  }
  if (props.hasSavedFallback && !enabled) {
    description = t(
      'Saving with fallback off removes its URL, credential, and model mappings.'
    )
  }
  let credentialPrompt = t(getKeyPromptForType(type))
  if (vertexJson) {
    credentialPrompt = t('Enter one Vertex AI service account JSON object')
  }
  if (type === 33 && awsKeyType === 'api_key') {
    credentialPrompt = t('Enter API Key, format: APIKey|Region')
  }
  let savedKeyHint: string | undefined
  if (props.hasSavedFallback) {
    savedKeyHint = props.canKeepCredential
      ? t('Leave blank to keep the saved fallback credential.')
      : t(
          'Enter a new fallback credential for the selected provider and key format.'
        )
  }

  return (
    <SideDrawerSection>
      <SideDrawerSectionHeader
        title={t('Credentials')}
        description={t('Authentication')}
        icon={<KeyRound className='h-4 w-4' aria-hidden='true' />}
        iconTone='success'
      />
      {props.children}
      <FormField
        control={form.control}
        name='fallback_enabled'
        render={({ field }) => (
          <FormItem className={sideDrawerSwitchItemClassName()}>
            <div className='space-y-1'>
              <FormLabel>{t('Use a fallback endpoint')}</FormLabel>
              <FormDescription>{description}</FormDescription>
              <FormMessage />
            </div>
            <FormControl>
              <Switch
                nativeButton
                render={<button type='button' />}
                checked={field.value}
                disabled={props.disabled || (!fallbackSupported && !enabled)}
                ref={field.ref}
                onBlur={field.onBlur}
                onCheckedChange={(checked) => {
                  field.onChange(checked)
                  if (!checked) {
                    form.clearErrors(['fallback_base_url', 'fallback_key'])
                  }
                }}
              />
            </FormControl>
          </FormItem>
        )}
      />
      {enabled && fallbackSupported && (
        <div className='border-border/60 grid gap-4 rounded-lg border p-4'>
          <FormField
            control={form.control}
            name='fallback_base_url'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Fallback base URL')}</FormLabel>
                <FormControl>
                  <Input
                    {...field}
                    inputMode='url'
                    aria-required='true'
                    autoCapitalize='none'
                    spellCheck={false}
                    disabled={props.disabled}
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'Upgraded realtime sessions are not retried. Non-credential header overrides and passthrough rules still apply. Use {api_key} for the fallback credential.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='fallback_key'
            render={({ field }) => {
              const credentialProps = {
                ...field,
                disabled: props.disabled,
                'aria-required': !props.canKeepCredential,
                autoComplete: 'new-password',
                autoCapitalize: 'none',
                autoCorrect: 'off',
                spellCheck: false,
                placeholder: credentialPrompt,
              }
              return (
                <FormItem>
                  <FormLabel>{t('Fallback credential')}</FormLabel>
                  <FormControl>
                    {type === 57 || vertexJson ? (
                      <Textarea
                        {...credentialProps}
                        rows={3}
                        className='font-mono [-webkit-text-security:disc]'
                      />
                    ) : (
                      <Input {...credentialProps} type='password' />
                    )}
                  </FormControl>
                  {savedKeyHint && (
                    <FormDescription>{savedKeyHint}</FormDescription>
                  )}
                  <FormMessage />
                </FormItem>
              )
            }}
          />
        </div>
      )}
    </SideDrawerSection>
  )
}
