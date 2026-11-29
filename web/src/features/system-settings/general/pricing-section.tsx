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
import type { Resolver } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import * as z from 'zod'

import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { DEFAULT_CURRENCY_CONFIG } from '@/stores/system-config-store'

import { FormDirtyIndicator } from '../components/form-dirty-indicator'
import { FormNavigationGuard } from '../components/form-navigation-guard'
import {
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useSaveOptions } from '../hooks/use-save-options'
import { useSettingsForm } from '../hooks/use-settings-form'
import { safeNumberFieldProps } from '../utils/numeric-field'
import { CurrencyModeField } from './currency-mode-field'

const createPricingSchema = (t: (key: string) => string) => {
  const rate = z.coerce
    .number()
    .positive(t('Exchange rate must be greater than 0'))
  const symbol = z.string().max(8).optional()
  return z.object({
    QuotaPerUnit: z.coerce.number().min(0, t('Value must be at least 0')),
    USDExchangeRate: rate,
    DisplayTokenStatEnabled: z.boolean(),
    general_setting: z
      .object({
        quota_display_type: z.enum(['USD', 'CNY', 'TOKENS', 'CUSTOM']),
        custom_currency_symbol: symbol,
        custom_currency_exchange_rate: rate.optional(),
        model_price_display_type: z.enum(['USD', 'CNY', 'CUSTOM']),
        model_price_custom_symbol: symbol,
        model_price_custom_exchange_rate: rate.optional(),
      })
      .superRefine((settings, ctx) => {
        for (const [mode, symbolKey, rateKey] of [
          [
            settings.quota_display_type,
            'custom_currency_symbol',
            'custom_currency_exchange_rate',
          ],
          [
            settings.model_price_display_type,
            'model_price_custom_symbol',
            'model_price_custom_exchange_rate',
          ],
        ] as const) {
          if (mode !== 'CUSTOM') continue
          if (!settings[symbolKey]?.trim()) {
            ctx.addIssue({
              code: 'custom',
              path: [symbolKey],
              message: t('Custom currency symbol is required'),
            })
          }
          if (settings[rateKey] == null) {
            ctx.addIssue({
              code: 'custom',
              path: [rateKey],
              message: t('Exchange rate is required'),
            })
          }
        }
      }),
  })
}

export type PricingFormValues = z.infer<ReturnType<typeof createPricingSchema>>

type PricingSectionProps = {
  defaultValues: PricingFormValues
}

export function PricingSection({ defaultValues }: PricingSectionProps) {
  const { t } = useTranslation()
  const { saveOptions, isSaving } = useSaveOptions()

  const pricingSchema = createPricingSchema(t)

  const { form, handleSubmit, handleReset, isDirty, isSubmitting } =
    useSettingsForm<PricingFormValues>({
      resolver: zodResolver(pricingSchema) as Resolver<
        PricingFormValues,
        unknown,
        PricingFormValues
      >,
      defaultValues,
      onSubmit: async (_data, changedFields) =>
        saveOptions(
          Object.entries(changedFields)
            .filter(([, value]) => value != null)
            .map(([key, value]) => ({ key, value: String(value) }))
        ),
    })

  const balanceMode = form.watch('general_setting.quota_display_type')
  const modelMode = form.watch('general_setting.model_price_display_type')
  const showQuotaPerUnit =
    balanceMode === 'TOKENS' ||
    defaultValues.QuotaPerUnit !== DEFAULT_CURRENCY_CONFIG.quotaPerUnit
  const usesCny = balanceMode === 'CNY' || modelMode === 'CNY'

  return (
    <>
      <FormNavigationGuard when={isDirty} />

      <SettingsSection title={t('Pricing & Display')}>
        <Form {...form}>
          <SettingsForm onSubmit={handleSubmit}>
            <SettingsPageFormActions
              onSave={handleSubmit}
              onReset={handleReset}
              isSaving={isSaving || isSubmitting}
              isResetDisabled={!isDirty}
            />
            <FormDirtyIndicator isDirty={isDirty} />
            {showQuotaPerUnit && (
              <FormField
                control={form.control}
                name='QuotaPerUnit'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Quota Per Unit')}</FormLabel>
                    <FormControl>
                      <Input
                        type='number'
                        step='0.01'
                        value={field.value as number}
                        disabled
                        name={field.name}
                        onBlur={field.onBlur}
                        ref={field.ref}
                      />
                    </FormControl>
                    <FormDescription>
                      {t('Number of tokens per unit quota')}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}

            <CurrencyModeField
              control={form.control}
              scope='balance'
              mode={balanceMode}
            />
            <CurrencyModeField
              control={form.control}
              scope='model'
              mode={modelMode}
            />

            {(balanceMode !== 'TOKENS' || usesCny) && (
              <FormField
                control={form.control}
                name='USDExchangeRate'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>
                      {usesCny ? t('CNY per USD') : t('USD Exchange Rate')}
                    </FormLabel>
                    <FormControl>
                      <Input
                        type='number'
                        step='0.01'
                        {...safeNumberFieldProps(field)}
                      />
                    </FormControl>
                    <FormDescription>
                      {usesCny
                        ? t(
                            'CNY per US dollar for balance and model price displays.'
                          )
                        : t(
                            'Real exchange rate between USD and your payment gateway currency'
                          )}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}

            <FormField
              control={form.control}
              name='DisplayTokenStatEnabled'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Display Token Statistics')}</FormLabel>
                    <FormDescription>
                      {t('Show token usage statistics in the UI')}
                    </FormDescription>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />
          </SettingsForm>
        </Form>
      </SettingsSection>
    </>
  )
}
