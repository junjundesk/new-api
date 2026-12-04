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
import { ArrowRight, Code, Plus, Table, Trash2, X } from 'lucide-react'
import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { JsonCodeEditor } from '@/components/json-code-editor'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

import {
  normalizeCandidateModels,
  parseFallbackModelMapping,
} from '../lib/model-mapping-validation'

type ModelMappingEditorProps = {
  value: string
  onChange: (value: string) => void
  disabled?: boolean
  sourceModelOptions?: string[]
  targetModelOptions?: string[]
  // Only the individual channel editor can update its endpoint configuration.
  fallback?: {
    value: string
    disabled: boolean
    onChange: (value: string) => void
  }
}

type MappingRow = {
  id: string
  from: string
  tos: string[]
  endpointModel?: string
}

export const MAX_CANDIDATE_MODELS_PER_SOURCE = 32

const DUPLICATE_MAPPING_SENTINEL = '{ "duplicate_source_models": '

function getDuplicateSources(rows: MappingRow[]): string[] {
  const seen = new Set<string>()
  const duplicates = new Set<string>()

  for (const row of rows) {
    const source = row.from.trim()
    if (!source) continue
    if (seen.has(source)) {
      duplicates.add(source)
    } else {
      seen.add(source)
    }
  }

  return [...duplicates]
}

function serializePrimaryRows(rows: MappingRow[]): string {
  const entries: [string, string | string[]][] = []
  for (const row of rows) {
    const from = row.from.trim()
    const tos = row.tos.map((name) => name.trim()).filter(Boolean)
    if (!from || tos.length === 0) continue
    entries.push([from, tos.length === 1 ? tos[0] : tos])
  }
  return entries.length
    ? JSON.stringify(Object.fromEntries(entries), null, 2)
    : ''
}

function serializeEndpointRows(rows: MappingRow[]): string {
  const entries = rows.flatMap((row) => {
    const target = row.endpointModel?.trim()
    return target ? [[row.from.trim(), target]] : []
  })
  return entries.length ? JSON.stringify(Object.fromEntries(entries)) : ''
}

export function ModelMappingEditor(props: ModelMappingEditorProps) {
  const { t } = useTranslation()
  const sourceListId = useId()
  const targetListId = useId()
  const [mode, setMode] = useState<'visual' | 'json'>('visual')
  const [rows, setRows] = useState<MappingRow[]>([])
  const [jsonValue, setJsonValue] = useState(props.value)
  const [jsonError, setJsonError] = useState<string | null>(null)
  const nextRowIdRef = useRef(0)
  const lastEmittedJsonRef = useRef<string | null>(null)
  const fallbackValue = props.fallback?.value ?? ''
  const lastEmittedFallbackRef = useRef('')
  const duplicateSources = useMemo(() => getDuplicateSources(rows), [rows])

  const createRowId = useCallback(() => {
    nextRowIdRef.current += 1
    return `mapping-${nextRowIdRef.current}`
  }, [])

  const parseJsonToRows = useCallback(
    (json: string): boolean => {
      try {
        const parsed = JSON.parse(json.trim() || '{}')
        const endpoints = parseFallbackModelMapping(fallbackValue)
        if (!endpoints) {
          setJsonError(
            t(
              'Enter a valid source model and one fallback endpoint model per mapping.'
            )
          )
          return false
        }
        if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
          setJsonError(t('Model mapping must be a valid JSON object'))
          return false
        }
        const entries = Object.entries(parsed)
        const invalidValue = entries.find(
          ([, to]) => normalizeCandidateModels(to) === null
        )
        if (invalidValue) {
          setJsonError(
            t(
              'Model mapping values must be a model name or an array of model names'
            )
          )
          return false
        }
        const sources = new Set([
          ...Object.keys(parsed),
          ...Object.keys(endpoints),
        ])
        setRows((previousRows) => {
          const ids = new Map(previousRows.map((row) => [row.from, row.id]))
          return Array.from(sources, (from) => ({
            id: ids.get(from) ?? createRowId(),
            from,
            tos: Object.hasOwn(parsed, from)
              ? (normalizeCandidateModels(parsed[from]) ?? [])
              : [],
            endpointModel: Object.hasOwn(endpoints, from)
              ? endpoints[from]
              : undefined,
          }))
        })
        setJsonError(null)
        return true
      } catch {
        setJsonError(t('Model mapping must be valid JSON format'))
        return false
      }
    },
    [t, createRowId, fallbackValue]
  )

  // Parse JSON to rows when value changes externally. Values this component
  // just emitted are ignored: re-parsing them would rebuild the rows from JSON,
  // which cannot carry an empty candidate slot and would collapse rows the user
  // is still filling in.
  useEffect(() => {
    if (
      props.value === lastEmittedJsonRef.current &&
      fallbackValue === lastEmittedFallbackRef.current
    ) {
      return
    }
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setJsonValue(props.value)
    parseJsonToRows(props.value)
    lastEmittedJsonRef.current = props.value
    lastEmittedFallbackRef.current = fallbackValue
  }, [props.value, fallbackValue, parseJsonToRows])

  const syncRows = (updatedRows: MappingRow[]) => {
    setRows(updatedRows)
    const duplicates = getDuplicateSources(updatedRows)
    if (duplicates.length > 0) {
      setJsonError(t('Duplicate source model mappings are not allowed'))
      setJsonValue(DUPLICATE_MAPPING_SENTINEL)
      lastEmittedJsonRef.current = DUPLICATE_MAPPING_SENTINEL
      props.onChange(DUPLICATE_MAPPING_SENTINEL)
      return
    }

    setJsonError(null)
    const primary = serializePrimaryRows(updatedRows)
    // Editing only the endpoint must not rewrite the primary JSON, including
    // the operator's formatting or single-element candidate arrays.
    if (
      lastEmittedJsonRef.current === DUPLICATE_MAPPING_SENTINEL ||
      primary !== serializePrimaryRows(rows)
    ) {
      setJsonValue(primary)
      lastEmittedJsonRef.current = primary
      props.onChange(primary)
    }
    if (props.fallback && !props.fallback.disabled) {
      const endpoint = serializeEndpointRows(updatedRows)
      const existing = serializeEndpointRows(rows)
      if (endpoint !== existing || duplicateSources.length > 0) {
        lastEmittedFallbackRef.current = endpoint
        props.fallback.onChange(endpoint)
      }
    }
  }

  const setEndpointModel = (id: string, endpointModel?: string) => {
    syncRows(
      rows.map((row) => (row.id === id ? { ...row, endpointModel } : row))
    )
  }

  const handleAddRow = () => {
    const newRow: MappingRow = {
      id: createRowId(),
      from: '',
      tos: [],
    }
    syncRows([...rows, newRow])
  }

  const handleDeleteRow = (id: string) => {
    syncRows(rows.filter((row) => row.id !== id))
  }

  const handleSourceChange = (id: string, newValue: string) => {
    const updatedRows = rows.map((row) =>
      row.id === id ? { ...row, from: newValue } : row
    )
    syncRows(updatedRows)
  }

  const handleCandidateChange = (id: string, index: number, value: string) => {
    const updatedRows = rows.map((row) => {
      if (row.id !== id) return row
      const tos = [...row.tos]
      tos[index] = value
      return { ...row, tos }
    })
    syncRows(updatedRows)
  }

  const handleAddCandidate = (id: string) => {
    const updatedRows = rows.map((row) =>
      row.id === id ? { ...row, tos: [...row.tos, ''] } : row
    )
    syncRows(updatedRows)
  }

  const handleRemoveCandidate = (id: string, index: number) => {
    const updatedRows = rows.map((row) => {
      if (row.id !== id) return row
      const tos = row.tos.filter((_, itemIndex) => itemIndex !== index)
      // 至少要保留一个输入框，清空最后一个候选等同于取消该映射
      return { ...row, tos: tos.length > 0 ? tos : [''] }
    })
    syncRows(updatedRows)
  }

  const handleJsonChange = (newJson: string) => {
    setJsonValue(newJson)
    lastEmittedJsonRef.current = newJson
    props.onChange(newJson)
    parseJsonToRows(newJson)
  }

  const handleFillTemplate = () => {
    const template = JSON.stringify(
      {
        'gpt-3.5-turbo': 'gpt-3.5-turbo-0125',
        'claude-3-5-sonnet': [
          'claude-3-5-sonnet-20241022',
          'claude-3-5-sonnet-latest',
        ],
      },
      null,
      2
    )
    setJsonValue(template)
    lastEmittedJsonRef.current = template
    props.onChange(template)
    parseJsonToRows(template)
  }

  const handleModeChange = (nextMode: string) => {
    if (nextMode !== 'visual' && nextMode !== 'json') return
    setMode(nextMode)
  }

  const tooManyCandidates = useMemo(
    () =>
      rows.some(
        (row) =>
          row.tos.filter((item) => item.trim()).length >
          MAX_CANDIDATE_MODELS_PER_SOURCE
      ),
    [rows]
  )

  return (
    <div className='space-y-2'>
      <Tabs value={mode} onValueChange={handleModeChange} className='space-y-2'>
        <div className='flex items-center justify-between gap-3'>
          <TabsList>
            <TabsTrigger value='visual'>
              <Table className='h-4 w-4' aria-hidden='true' />
              {t('Visual')}
            </TabsTrigger>
            <TabsTrigger value='json'>
              <Code className='h-4 w-4' aria-hidden='true' />
              {t('JSON')}
            </TabsTrigger>
          </TabsList>
          <Button
            type='button'
            variant='link'
            size='sm'
            className='h-auto p-0'
            onClick={handleFillTemplate}
            disabled={props.disabled}
          >
            {t('Fill Template')}
          </Button>
        </div>

        {jsonError && (
          <Alert variant='destructive'>
            <AlertDescription>{jsonError}</AlertDescription>
          </Alert>
        )}

        {duplicateSources.length > 0 && (
          <Alert>
            <AlertDescription>
              {t('Duplicate source model(s): {{models}}', {
                models: duplicateSources.join(', '),
              })}
            </AlertDescription>
          </Alert>
        )}

        {tooManyCandidates && (
          <Alert variant='destructive'>
            <AlertDescription>
              {t('Use at most {{count}} candidate models per source', {
                count: MAX_CANDIDATE_MODELS_PER_SOURCE,
              })}
            </AlertDescription>
          </Alert>
        )}

        <TabsContent value='visual' className='space-y-3'>
          {rows.length > 0 ? (
            <div className='space-y-3'>
              {rows.map((row) => {
                const candidates = row.tos.length > 0 ? row.tos : ['']
                const sourceLocked =
                  props.disabled ||
                  (props.fallback?.disabled && row.endpointModel !== undefined)
                const atCandidateLimit =
                  candidates.filter((item) => item.trim()).length >=
                  MAX_CANDIDATE_MODELS_PER_SOURCE
                return (
                  <div
                    key={row.id}
                    className='bg-muted/30 space-y-2 rounded-lg border p-3'
                  >
                    <div className='flex items-center gap-2'>
                      <Input
                        value={row.from}
                        onChange={(e) =>
                          handleSourceChange(row.id, e.target.value)
                        }
                        placeholder={t('Original Model')}
                        disabled={sourceLocked}
                        list={sourceListId}
                        className='max-w-xs'
                        aria-label={t('Original Model')}
                      />
                      <ArrowRight
                        className='text-muted-foreground h-4 w-4 shrink-0'
                        aria-hidden='true'
                      />
                      <span className='text-muted-foreground text-xs'>
                        {candidates.filter((item) => item.trim()).length > 1
                          ? t('{{count}} models, tried in order', {
                              count: candidates.filter((item) => item.trim())
                                .length,
                            })
                          : t('Replacement Model')}
                      </span>
                      <Button
                        type='button'
                        variant='ghost'
                        size='icon'
                        onClick={() => handleDeleteRow(row.id)}
                        disabled={sourceLocked}
                        className='ml-auto h-8 w-8'
                        aria-label={t('Delete mapping')}
                      >
                        <Trash2 className='h-4 w-4' aria-hidden='true' />
                      </Button>
                    </div>

                    <div className='space-y-2'>
                      {candidates.map((candidate, index) => (
                        <div
                          // eslint-disable-next-line react/no-array-index-key -- editable candidate strings have no stable ids; index key keeps input focus
                          key={`${row.id}-${index}`}
                          className='flex items-center gap-2'
                        >
                          <Badge
                            variant={index === 0 ? 'default' : 'secondary'}
                            className='w-6 shrink-0 justify-center px-0 tabular-nums'
                          >
                            {index + 1}
                          </Badge>
                          <Input
                            value={candidate}
                            onChange={(e) =>
                              handleCandidateChange(
                                row.id,
                                index,
                                e.target.value
                              )
                            }
                            placeholder='gpt-3.5-turbo-0125'
                            disabled={props.disabled}
                            list={targetListId}
                            aria-label={t('Replacement Model')}
                          />
                          <Button
                            type='button'
                            variant='ghost'
                            size='icon'
                            onClick={() => handleRemoveCandidate(row.id, index)}
                            disabled={props.disabled}
                            className='h-9 w-9 shrink-0'
                            aria-label={t('Remove model')}
                          >
                            <X className='h-4 w-4' aria-hidden='true' />
                          </Button>
                        </div>
                      ))}
                      <div className='ml-8 flex flex-wrap gap-2'>
                        <Button
                          type='button'
                          variant='outline'
                          size='sm'
                          onClick={() => handleAddCandidate(row.id)}
                          disabled={props.disabled || atCandidateLimit}
                        >
                          <Plus className='h-3.5 w-3.5' aria-hidden='true' />
                          {t('Add Fallback Model')}
                        </Button>
                        {props.fallback && row.endpointModel === undefined && (
                          <Button
                            type='button'
                            variant='outline'
                            size='sm'
                            disabled={props.disabled || props.fallback.disabled}
                            onClick={() => setEndpointModel(row.id, '')}
                          >
                            <Plus className='h-3.5 w-3.5' aria-hidden='true' />
                            {t('Add fallback endpoint model')}
                          </Button>
                        )}
                      </div>
                      {props.fallback && row.endpointModel !== undefined && (
                        <div className='ml-8 space-y-1'>
                          <label
                            htmlFor={`${sourceListId}-${row.id}-endpoint`}
                            className='text-sm font-medium'
                          >
                            {t('Fallback endpoint model')}
                          </label>
                          <div className='flex items-center gap-2'>
                            <Input
                              id={`${sourceListId}-${row.id}-endpoint`}
                              value={row.endpointModel}
                              disabled={
                                props.disabled || props.fallback.disabled
                              }
                              onChange={(e) =>
                                setEndpointModel(row.id, e.target.value)
                              }
                            />
                            <Button
                              type='button'
                              variant='ghost'
                              size='icon'
                              disabled={
                                props.disabled || props.fallback.disabled
                              }
                              onClick={() => setEndpointModel(row.id)}
                              aria-label={t('Remove fallback endpoint model')}
                            >
                              <X className='h-4 w-4' aria-hidden='true' />
                            </Button>
                          </div>
                          <p className='text-muted-foreground text-xs'>
                            {t(
                              'Only used when retrying on the fallback endpoint. Leave blank to use the primary model mapping.'
                            )}
                          </p>
                        </div>
                      )}
                    </div>
                  </div>
                )
              })}
              <p className='text-muted-foreground text-xs'>
                {t(
                  'When the first model is unavailable, the request automatically retries the same channel with the next model in order.'
                )}
              </p>
            </div>
          ) : (
            <div className='text-muted-foreground flex h-24 items-center justify-center rounded-md border border-dashed text-sm'>
              {t(
                'No model mappings configured. Click "Add Mapping" to get started.'
              )}
            </div>
          )}
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={handleAddRow}
            disabled={props.disabled}
            className='w-full'
          >
            <Plus className='mr-2 h-4 w-4' />
            {t('Add Mapping')}
          </Button>
        </TabsContent>
        <TabsContent value='json'>
          <JsonCodeEditor
            value={jsonValue}
            onChange={handleJsonChange}
            placeholder={t('{"original-model": "replacement-model"}')}
            disabled={props.disabled}
            className={jsonError ? 'border-destructive' : undefined}
            aria-invalid={Boolean(jsonError)}
            ariaLabel={t('Model Mapping')}
          />
        </TabsContent>
      </Tabs>

      {props.sourceModelOptions && props.sourceModelOptions.length > 0 && (
        <datalist id={sourceListId}>
          {props.sourceModelOptions.map((model) => (
            <option key={model} value={model} />
          ))}
        </datalist>
      )}
      {props.targetModelOptions && props.targetModelOptions.length > 0 && (
        <datalist id={targetListId}>
          {props.targetModelOptions.map((model) => (
            <option key={model} value={model} />
          ))}
        </datalist>
      )}
    </div>
  )
}
