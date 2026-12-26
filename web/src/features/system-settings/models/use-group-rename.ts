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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useEffect, useMemo, useRef, useState } from 'react'
import type { UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { renamePricingGroups } from '../api'
import { useSaveOptions } from '../hooks/use-save-options'
import type { GroupRename, GroupRenameRequest } from '../types'
import { safeJsonParse } from '../utils/json-parser'
import type { GroupFormValues } from './group-ratio-form'
import {
  collectChangedOptionEntries,
  formatJsonForTextarea,
  normalizeJsonString,
} from './utils'

const groupOptionKeys: Record<string, string> = {
  GroupSpecialUsableGroup: 'group_ratio_setting.group_special_usable_group',
  GroupModelDescriptions: 'group_ratio_setting.group_model_descriptions',
}

const groupQueryRoots = new Set([
  'system-options',
  'groups',
  'user-groups',
  'playground-groups',
  'pricing',
  'channels',
  'keys',
  'api-key',
  'channel-chains',
  'token-auto-groups',
  'group-models',
  'user-models',
  'fallback-models',
  'token-model-mapping-options',
  'users',
  'admin-subscription-plans',
  'activity-codes',
  'activity-code-grants',
  'activity-grants',
  'activity-offers',
  'activity-group-models',
])

export function formatGroupValues(
  values: GroupFormValues,
  format: (value: string) => string = formatJsonForTextarea
): GroupFormValues {
  return {
    ...values,
    GroupRatio: format(values.GroupRatio),
    TopupGroupRatio: format(values.TopupGroupRatio),
    UserUsableGroups: format(values.UserUsableGroups),
    GroupGroupRatio: format(values.GroupGroupRatio),
    AutoGroups: format(values.AutoGroups),
    GroupSpecialUsableGroup: format(values.GroupSpecialUsableGroup),
    GroupModelDescriptions: format(values.GroupModelDescriptions),
  }
}

export function isRenameableGroup(name: string, target = false): boolean {
  return (
    name.length > 0 &&
    [...name].length <= 64 &&
    !/^(?:default$|auto$|chain:|[+-]:)/i.test(name) &&
    !/[,\p{Cc}]/u.test(name) &&
    (!target || !/\s/u.test(name))
  )
}

export function useGroupRename(
  form: UseFormReturn<GroupFormValues>,
  defaults: GroupFormValues
) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { saveOptions, isSaving } = useSaveOptions()
  const previousDefaults = useRef(defaults)
  const [saved, setSaved] = useState(defaults)
  const [renames, setRenames] = useState<GroupRename[]>([])
  const [repairOpen, setRepairOpen] = useState(false)
  const savedNames = useMemo(
    () =>
      Object.keys(
        safeJsonParse<Record<string, number>>(saved.GroupRatio, {
          fallback: {},
          silent: true,
        }) ?? {}
      ),
    [saved.GroupRatio]
  )

  useEffect(() => {
    // The settings registry builds a fresh object even when the group values are unchanged.
    if (
      !collectChangedOptionEntries(defaults, previousDefaults.current).length
    ) {
      return
    }
    previousDefaults.current = defaults
    setSaved(defaults)
    setRenames([])
    form.reset(formatGroupValues(defaults))
  }, [defaults, form])

  function trackRename(before: string, after: string | null) {
    const previous = renames.find((pair) => pair.new_group === before)
    const original = previous?.old_group ?? before
    if (after !== null && after !== original) {
      if (savedNames.includes(after)) {
        toast.error(t('Duplicate group names: {{names}}', { names: after }))
        return false
      }
      if (!isRenameableGroup(after, true) || !isRenameableGroup(original)) {
        toast.error(
          t(
            'Use a non-reserved group name of up to 64 characters without spaces, commas or control characters.'
          )
        )
        return false
      }
    }
    if (!savedNames.includes(original)) return true
    const next = renames.filter((pair) => pair !== previous)
    if (after !== null && after !== original) {
      if (next.length >= 64) {
        toast.error(t('Rename at most 64 groups at a time.'))
        return false
      }
      next.push({ old_group: original, new_group: after })
    }
    setRenames(next)
    return true
  }

  const { mutate, reset, isPending, variables, data, error } = useMutation({
    retry: false,
    mutationFn: async (request: GroupRenameRequest) => {
      const response = await renamePricingGroups(request)
      if (
        !response.success ||
        !response.data ||
        (!request.preview_id && !response.data.preview_id)
      ) {
        throw new Error(response.message || t('Request failed'))
      }
      return response.data
    },
    onSuccess: async (result, request) => {
      if (!request.preview_id) return
      if (!request.repair) {
        const values = form.getValues()
        setSaved(values)
        setRenames([])
        form.reset(values)
      }
      if (result.cache_warning) {
        toast.warning(
          t(
            'Changes saved, but some caches could not be refreshed. Check the server logs.'
          )
        )
      } else {
        toast.success(t('Group bindings updated'))
      }
      await queryClient.invalidateQueries({
        predicate: (query) => groupQueryRoots.has(String(query.queryKey[0])),
      })
      reset()
      setRepairOpen(false)
    },
  })

  async function save(values: GroupFormValues) {
    if (isSaving || isPending || variables || repairOpen) return
    const original = formatGroupValues(saved, normalizeJsonString)
    const current = formatGroupValues(values, normalizeJsonString)
    const updates = collectChangedOptionEntries(
      current,
      original,
      groupOptionKeys
    )
    if (!renames.length) {
      if (await saveOptions(updates)) {
        setSaved(values)
        form.reset(values)
      }
      return
    }
    // The baseline has exactly the same mapped option keys as the edits.
    const baseline = collectChangedOptionEntries(
      original,
      current,
      groupOptionKeys
    )
    mutate({
      repair: false,
      renames,
      options: Object.fromEntries(
        updates.map(({ key, value }) => [key, String(value)])
      ),
      baseline: Object.fromEntries(
        baseline.map(({ key, value }) => [key, String(value)])
      ),
    })
  }

  return {
    trackRename,
    savedNames,
    save,
    isSaving,
    renames,
    openRepair: () => setRepairOpen(true),
    dialog:
      repairOpen || variables
        ? {
            repair: repairOpen,
            request: variables,
            preview: data,
            error: error?.message,
            pending: isPending,
            onSubmit: mutate,
            onClose: () => {
              if (!isPending) {
                reset()
                setRepairOpen(false)
              }
            },
          }
        : null,
  }
}
