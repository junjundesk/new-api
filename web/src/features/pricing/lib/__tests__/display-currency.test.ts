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
import { afterEach, expect, it } from 'vitest'

import { mapStatusDataToConfig } from '@/hooks/use-system-config'
import {
  formatLocalCurrencyAmount,
  formatQuotaWithCurrency,
} from '@/lib/currency'
import { useSystemConfigStore } from '@/stores/system-config-store'

import type { PricingModel } from '../../types'
import { formatDynamicUnitPrice } from '../dynamic-price'
import { formatPrice, formatRequestPrice } from '../price'

const model: PricingModel = {
  id: 1,
  model_name: 'example',
  quota_type: 0,
  model_ratio: 1,
  completion_ratio: 1,
  enable_groups: ['default'],
  group_ratio: { default: 1 },
}
const initial = useSystemConfigStore.getInitialState()
afterEach(() => {
  useSystemConfigStore.setState(initial)
  useSystemConfigStore.persist.clearStorage()
})

it.each([
  ['CNY', 'USD', '¥14', '$2', '¥2'],
  ['USD', 'CNY', '$2', '¥14', '$2'],
  ['TOKENS', 'CNY', '200', '¥14', '$2'],
  ['CUSTOM', 'CUSTOM', 'HK$ 16', '€ 1.8', 'HK$ 2'],
] as const)(
  'quotes models in %s-account / %s-model mode without changing wallet amounts',
  (wallet, prices, balance, unitPrice, payment) => {
    useSystemConfigStore.getState().setConfig(
      mapStatusDataToConfig({
        quota_display_type: wallet,
        model_price_display_type: prices,
        quota_per_unit: 100,
        usd_exchange_rate: 7,
        custom_currency_symbol: 'HK$',
        custom_currency_exchange_rate: 8,
        model_price_custom_symbol: '€',
        model_price_custom_exchange_rate: 0.9,
      })
    )
    expect(formatQuotaWithCurrency(200)).toBe(balance)
    expect(formatLocalCurrencyAmount(2)).toBe(payment)
    expect(formatPrice(model, 'input', 'M')).toBe(unitPrice)
    expect(
      formatRequestPrice({ ...model, quota_type: 1, model_price: 2 })
    ).toBe(unitPrice)
    expect(formatDynamicUnitPrice(2, { tokenUnit: 'M' })).toBe(unitPrice)
  }
)

it('converts gateway recharge prices to the chosen model currency only once', () => {
  useSystemConfigStore.getState().setConfig(
    mapStatusDataToConfig({
      quota_display_type: 'CNY',
      model_price_display_type: 'CUSTOM',
      usd_exchange_rate: 8,
      model_price_custom_symbol: '€',
      model_price_custom_exchange_rate: 0.9,
    })
  )
  // A $2 unit costs ¥8 at ¥4 per USD of credit; at ¥8/USD that is €0.90.
  expect(formatPrice(model, 'input', 'M', true, 4, 8)).toBe('€ 0.9')
  expect(
    formatDynamicUnitPrice(2, {
      tokenUnit: 'M',
      showRechargePrice: true,
      priceRate: 4,
      usdExchangeRate: 8,
    })
  ).toBe('€ 0.9')
})

it('keeps a legacy custom price currency when status has no separate model setting', () => {
  useSystemConfigStore.getState().setConfig(
    mapStatusDataToConfig({
      quota_display_type: 'CUSTOM',
      custom_currency_symbol: 'HK$',
      custom_currency_exchange_rate: 8,
    })
  )
  expect(formatPrice(model, 'input', 'M')).toBe('HK$ 16')
})
