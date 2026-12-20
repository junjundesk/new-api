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

import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Combobox,
  ComboboxCollection,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
  ComboboxTrigger,
} from '@/components/ui/combobox'

import {
  GROUP_FILTER_ALL_VALUE,
  buildGroupFilterOptions,
  type GroupFilterOption,
} from '../lib/group-filter'

interface GroupFilterSelectProps {
  value?: string
  groups?: readonly string[] | Record<string, unknown>
  ratios?: Record<string, number | string>
  onChange: (group: string | undefined) => void
}

export function GroupFilterSelect(props: GroupFilterSelectProps) {
  const { t } = useTranslation()
  const allLabel = t('All Groups')
  const options = useMemo(() => {
    const base = buildGroupFilterOptions(props.groups, allLabel, props.ratios)
    if (props.value && !base.some((option) => option.value === props.value)) {
      base.push({ value: props.value, label: props.value })
    }
    return base
  }, [props.groups, props.value, props.ratios, allLabel])

  const selectedValue = props.value || GROUP_FILTER_ALL_VALUE
  const selected = options.find((option) => option.value === selectedValue)

  return (
    <Combobox<GroupFilterOption>
      items={options}
      filter={(option, query) =>
        option.label.toLowerCase().includes(query.toLowerCase())
      }
      value={selected ?? null}
      autoHighlight
      onValueChange={(option) => {
        if (!option) return
        props.onChange(
          option.value === GROUP_FILTER_ALL_VALUE ? undefined : option.value
        )
      }}
    >
      <ComboboxTrigger
        render={
          <Button
            type='button'
            variant='outline'
            className='w-full justify-between font-normal'
          />
        }
      >
        <span className='truncate'>{selected?.label ?? allLabel}</span>
      </ComboboxTrigger>
      <ComboboxContent aria-label={t('Group')} className='min-w-56'>
        <ComboboxInput
          showTrigger={false}
          aria-label={t('Search groups...')}
          placeholder={t('Search groups...')}
        />
        <ComboboxEmpty>{t('No group found.')}</ComboboxEmpty>
        <ComboboxList>
          <ComboboxCollection>
            {(option: GroupFilterOption) => (
              <ComboboxItem key={option.value} value={option}>
                <span className='break-all'>{option.label}</span>
              </ComboboxItem>
            )}
          </ComboboxCollection>
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  )
}
