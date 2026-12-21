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
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'

import { revealExternalKey } from '../api'

export function ExternalKeyDialog(props: {
  title: string
  secret: string
  initiallyVisible?: boolean
  onClose: () => void
}) {
  const { t } = useTranslation()
  const { copyToClipboard } = useCopyToClipboard()
  const [visible, setVisible] = useState(props.initiallyVisible ?? false)
  const inputId = useId()
  return (
    <Dialog
      open
      title={props.title}
      description={t(
        'Use this key with the same API base URL as your personal keys.'
      )}
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
    >
      <div className='space-y-3'>
        <Label htmlFor={inputId}>{t('External key')}</Label>
        <div className='flex items-center gap-2'>
          <Input
            id={inputId}
            type={visible ? 'text' : 'password'}
            readOnly
            autoComplete='off'
            spellCheck={false}
            value={props.secret}
            className='min-w-0 font-mono'
            onFocus={(e) => e.target.select()}
          />
          <Button
            type='button'
            variant='outline'
            aria-controls={inputId}
            onClick={() => setVisible(!visible)}
          >
            {visible ? t('Hide') : t('Show')}
          </Button>
        </div>
        <div className='flex justify-end gap-2'>
          <Button variant='outline' onClick={props.onClose}>
            {t('Close')}
          </Button>
          <Button onClick={() => void copyToClipboard(props.secret)}>
            {t('Copy Key')}
          </Button>
        </div>
      </div>
    </Dialog>
  )
}

export function RevealExternalKey(props: { id: number; name: string }) {
  const { t } = useTranslation()
  const { copyToClipboard } = useCopyToClipboard()
  const [secret, setSecret] = useState('')
  const [loading, setLoading] = useState(false)
  async function reveal() {
    setLoading(true)
    try {
      const value = await revealExternalKey(props.id)
      setSecret(value)
      await copyToClipboard(value)
    } catch (error) {
      toast.error(
        error instanceof Error && error.message
          ? error.message
          : t('Request failed')
      )
    } finally {
      setLoading(false)
    }
  }
  return (
    <>
      <Button variant='outline' size='sm' onClick={reveal} disabled={loading}>
        {loading ? t('Loading...') : t('Reveal key')}
      </Button>
      {secret && (
        <ExternalKeyDialog
          title={`#${props.id} · ${props.name}`}
          secret={secret}
          initiallyVisible
          onClose={() => setSecret('')}
        />
      )}
    </>
  )
}
