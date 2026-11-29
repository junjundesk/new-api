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
import { Copy } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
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

import type { ModelRatioData } from './model-pricing-core'
import {
  getModeLabel,
  getPriceSummary,
  type ModelPricingCopyCatalog,
  type ModelPricingSnapshot,
} from './model-pricing-snapshots'

type ModelPricingCopyFromProps = {
  catalog: ModelPricingCopyCatalog
  targetName: string
  hasPricingDraft: boolean
  disabled?: boolean
  onCopy: (draft: ModelRatioData) => void
}

export function ModelPricingCopyFrom(props: ModelPricingCopyFromProps) {
  const { t } = useTranslation()
  const [pendingSource, setPendingSource] =
    useState<ModelPricingSnapshot | null>(null)
  const sources = useMemo(
    () => props.catalog.sources.filter((row) => row.name !== props.targetName),
    [props.catalog.sources, props.targetName]
  )

  function copyToDraft(source: ModelPricingSnapshot) {
    // Legacy fixed prices can coexist with inactive token ratios. Copy only
    // the effective fixed price; expression models keep their fallback rates.
    const draft =
      source.billingMode === 'per-request'
        ? {
            name: props.targetName,
            billingMode: source.billingMode,
            price: source.price,
          }
        : { ...source, name: props.targetName }
    props.onCopy(draft)
    setPendingSource(null)
    toast.info(
      t('Copied pricing from {{source}} to {{target}}. Save to apply.', {
        source: source.name,
        target: props.targetName,
      })
    )
  }

  return (
    <>
      <Combobox<ModelPricingSnapshot>
        items={sources}
        itemToStringLabel={(row) => row.name}
        value={null}
        disabled={props.disabled}
        autoHighlight
        onValueChange={(source, { reason }) => {
          if (!source || reason !== 'item-press') return
          if (
            props.hasPricingDraft ||
            props.catalog.configuredNames.has(props.targetName)
          ) {
            setPendingSource(source)
          } else {
            copyToDraft(source)
          }
        }}
      >
        <ComboboxTrigger
          aria-label={t('Copy pricing from model')}
          render={<Button type='button' size='sm' variant='outline' />}
        >
          <Copy aria-hidden='true' data-icon='inline-start' />
          {t('Copy pricing from model')}
        </ComboboxTrigger>
        <ComboboxContent
          aria-label={t('Copy pricing from model')}
          align='end'
          className='w-80 min-w-0'
        >
          <ComboboxInput
            showTrigger={false}
            aria-label={t('Search models')}
            placeholder={t('Search models...')}
          />
          <ComboboxEmpty>{t('No priced models found')}</ComboboxEmpty>
          <ComboboxList>
            <ComboboxCollection>
              {(source: ModelPricingSnapshot) => (
                <ComboboxItem key={source.name} value={source}>
                  <span className='grid min-w-0 gap-0.5'>
                    <span className='font-medium break-all'>{source.name}</span>
                    <span className='text-muted-foreground text-xs'>
                      {t(getModeLabel(source.billingMode))} ·{' '}
                      {getPriceSummary(source, t)}
                    </span>
                  </span>
                </ComboboxItem>
              )}
            </ComboboxCollection>
          </ComboboxList>
        </ComboboxContent>
      </Combobox>
      {pendingSource && (
        <ConfirmDialog
          open
          onOpenChange={(open) => {
            if (!open) setPendingSource(null)
          }}
          title={t('Replace model pricing?')}
          desc={t(
            'Replace the current pricing for {{target}} with the saved pricing from {{source}}? Unsaved pricing edits to {{target}} will be discarded.',
            {
              target: props.targetName,
              source: pendingSource.name,
            }
          )}
          confirmText={t('Replace')}
          disabled={props.disabled}
          handleConfirm={() => copyToDraft(pendingSource)}
        />
      )}
    </>
  )
}
