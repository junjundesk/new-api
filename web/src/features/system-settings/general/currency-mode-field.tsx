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
import type { Control } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import type { CurrencyDisplayType } from '@/stores/system-config-store'

import type { PricingFormValues } from './pricing-section'

type CurrencyModeFieldProps = {
  control: Control<PricingFormValues>
  scope: 'balance' | 'model'
  mode: CurrencyDisplayType
}

export function CurrencyModeField(props: CurrencyModeFieldProps) {
  const { t } = useTranslation()
  const isBalance = props.scope === 'balance'
  const choices = [
    { value: 'USD', label: t('USD') },
    { value: 'CNY', label: t('CNY') },
    { value: 'CUSTOM', label: t('Custom Currency') },
  ]
  if (isBalance && props.mode === 'TOKENS') {
    choices.push({ value: 'TOKENS', label: t('Tokens Only') })
  }
  const label = isBalance
    ? t('Account balance currency')
    : t('Model price currency')

  return (
    <fieldset className='min-w-0 space-y-4' aria-label={label}>
      <FormField
        control={props.control}
        name={
          isBalance
            ? 'general_setting.quota_display_type'
            : 'general_setting.model_price_display_type'
        }
        render={({ field }) => (
          <FormItem>
            <FormLabel>{label}</FormLabel>
            <Select
              items={choices}
              value={field.value}
              onValueChange={field.onChange}
            >
              <FormControl>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
              </FormControl>
              <SelectContent alignItemWithTrigger={false}>
                <SelectGroup>
                  {choices.map((choice) => (
                    <SelectItem key={choice.value} value={choice.value}>
                      {choice.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
            <FormDescription>
              {isBalance
                ? t('Choose how quota values are shown to users')
                : t(
                    'Model unit prices use this currency. Changing it does not change charges.'
                  )}
            </FormDescription>
            <FormMessage />
          </FormItem>
        )}
      />
      {props.mode === 'CUSTOM' && (
        <div className='grid gap-4 sm:grid-cols-2'>
          <FormField
            control={props.control}
            shouldUnregister
            name={
              isBalance
                ? 'general_setting.custom_currency_symbol'
                : 'general_setting.model_price_custom_symbol'
            }
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Custom Currency Symbol')}</FormLabel>
                <FormControl>
                  <Input
                    {...field}
                    value={field.value ?? ''}
                    maxLength={8}
                    placeholder={t('e.g. ¥ or HK$')}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={props.control}
            shouldUnregister
            name={
              isBalance
                ? 'general_setting.custom_currency_exchange_rate'
                : 'general_setting.model_price_custom_exchange_rate'
            }
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Units per USD')}</FormLabel>
                <FormControl>
                  <Input
                    {...field}
                    type='number'
                    step='any'
                    value={field.value ?? ''}
                    onChange={(e) => field.onChange(e.target.value)}
                    placeholder={t('e.g. 8 means 1 USD = 8 units')}
                  />
                </FormControl>
                <FormDescription>
                  {t('Conversion rate from USD to your custom currency')}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
        </div>
      )}
    </fieldset>
  )
}
