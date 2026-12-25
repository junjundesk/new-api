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
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from '@/components/ui/select'

import { SettingsSection } from '../components/settings-section'
import { useSaveOptions } from '../hooks/use-save-options'
import type { ModelFreeMatchType, ModelFreeRule } from '../types'

type ModelFreeRulesSectionProps = {
  value: ModelFreeRule[]
}

type EditableModelFreeRule = ModelFreeRule & {
  id: number
}

const OPTION_KEY = 'ModelFreeRules'

function isModelFreeMatchType(value: unknown): value is ModelFreeMatchType {
  return value === 'contains' || value === 'equals'
}

function isModelFreeRule(value: unknown): value is ModelFreeRule {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) {
    return false
  }

  const rule = value as Record<string, unknown>
  return typeof rule.model === 'string' && isModelFreeMatchType(rule.match_type)
}

function normalizeModelFreeRules(value: unknown): ModelFreeRule[] {
  if (!Array.isArray(value)) return []
  return value
    .filter(isModelFreeRule)
    .map((rule) => ({ model: rule.model, match_type: rule.match_type }))
}

export function ModelFreeRulesSection(props: ModelFreeRulesSectionProps) {
  const { t } = useTranslation()
  const { saveOptions, isSaving } = useSaveOptions()
  const [rules, setRules] = useState<EditableModelFreeRule[]>(() =>
    normalizeModelFreeRules(props.value).map((rule, id) => ({ ...rule, id }))
  )
  const [nextRuleId, setNextRuleId] = useState(() => rules.length)
  const [isDirty, setIsDirty] = useState(false)

  useEffect(() => {
    if (isDirty) return

    const nextRules = normalizeModelFreeRules(props.value).map((rule, id) => ({
      ...rule,
      id,
    }))
    setRules(nextRules)
    setNextRuleId(nextRules.length)
  }, [isDirty, props.value])

  const hasEmptyModel = rules.some((rule) => rule.model.trim() === '')

  const updateRule = (ruleId: number, updates: Partial<ModelFreeRule>) => {
    setIsDirty(true)
    setRules((currentRules) =>
      currentRules.map((rule) =>
        rule.id === ruleId ? { ...rule, ...updates } : rule
      )
    )
  }

  const handleSave = async () => {
    if (hasEmptyModel) return
    const persisted = await saveOptions(
      [
        {
          key: OPTION_KEY,
          value: JSON.stringify(
            rules.map(({ model, match_type }) => ({ model, match_type }))
          ),
        },
      ],
      { successMessage: 'Model free rules saved successfully' }
    )
    if (persisted) setIsDirty(false)
  }

  return (
    <SettingsSection title={t('Model Free Rules')}>
      <div className='space-y-4'>
        <p className='text-muted-foreground text-sm'>
          {t('Add model name rules that match by substring or exact equality.')}
        </p>

        {rules.length === 0 ? (
          <p className='text-muted-foreground text-sm'>
            {t('No free model rules configured')}
          </p>
        ) : (
          <div className='space-y-3'>
            {rules.map((rule, index) => {
              const modelInputId = `model-free-rule-${rule.id}`
              const modelErrorId = `${modelInputId}-error`
              const matchTypeId = `${modelInputId}-match-type`
              const isModelEmpty = rule.model.trim() === ''

              return (
                <div
                  key={rule.id}
                  className='grid gap-3 rounded-lg border p-3 sm:grid-cols-[minmax(0,1fr)_12rem_auto] sm:items-end'
                >
                  <div className='space-y-1.5'>
                    <label
                      htmlFor={modelInputId}
                      className='text-sm font-medium'
                    >
                      {t('Model name')}
                    </label>
                    <Input
                      id={modelInputId}
                      value={rule.model}
                      placeholder='gpt-4o-mini'
                      disabled={isSaving}
                      aria-invalid={isModelEmpty}
                      aria-describedby={isModelEmpty ? modelErrorId : undefined}
                      onChange={(event) =>
                        updateRule(rule.id, { model: event.target.value })
                      }
                    />
                    {isModelEmpty ? (
                      <p id={modelErrorId} className='text-destructive text-sm'>
                        {t('Enter a model name.')}
                      </p>
                    ) : null}
                  </div>

                  <div className='space-y-1.5'>
                    <label
                      htmlFor={matchTypeId}
                      className='text-sm font-medium'
                    >
                      {t('Match type')}
                    </label>
                    <Select
                      value={rule.match_type}
                      onValueChange={(value) => {
                        if (!isSaving && isModelFreeMatchType(value)) {
                          updateRule(rule.id, { match_type: value })
                        }
                      }}
                    >
                      <SelectTrigger
                        id={matchTypeId}
                        className='w-full'
                        disabled={isSaving}
                        aria-label={t('Match type for rule {{index}}', {
                          index: index + 1,
                        })}
                      >
                        <span>
                          {rule.match_type === 'contains'
                            ? t('Contains')
                            : t('Equals')}
                        </span>
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value='contains'>
                          {t('Contains')}
                        </SelectItem>
                        <SelectItem value='equals'>{t('Equals')}</SelectItem>
                      </SelectContent>
                    </Select>
                  </div>

                  <Button
                    type='button'
                    variant='outline'
                    disabled={isSaving}
                    onClick={() => {
                      setIsDirty(true)
                      setRules((currentRules) =>
                        currentRules.filter(
                          (currentRule) => currentRule.id !== rule.id
                        )
                      )
                    }}
                    aria-label={t('Remove rule {{index}}', {
                      index: index + 1,
                    })}
                  >
                    {t('Remove')}
                  </Button>
                </div>
              )
            })}
          </div>
        )}

        <div className='flex flex-wrap justify-between gap-2'>
          <Button
            type='button'
            variant='outline'
            disabled={isSaving}
            onClick={() => {
              setIsDirty(true)
              setRules((currentRules) => [
                ...currentRules,
                { id: nextRuleId, model: '', match_type: 'contains' },
              ])
              setNextRuleId((currentRuleId) => currentRuleId + 1)
            }}
          >
            {t('Add Rule')}
          </Button>
          <Button
            type='button'
            disabled={isSaving || hasEmptyModel}
            onClick={() => void handleSave()}
          >
            {isSaving ? t('Saving...') : t('Save Model Free Rules')}
          </Button>
        </div>
      </div>
    </SettingsSection>
  )
}
