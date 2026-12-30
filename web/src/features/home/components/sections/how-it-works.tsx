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
import { Settings, Zap, BarChart3 } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { AnimateInView } from '@/components/animate-in-view'

export function HowItWorks() {
  const { t } = useTranslation()

  const steps = [
    {
      num: '1',
      title: t('Configure'),
      desc: t(
        'Add your API keys, set up channels and configure access permissions'
      ),
      icon: <Settings className='size-6' strokeWidth={1.5} />,
    },
    {
      num: '2',
      title: t('Connect'),
      desc: t(
        'Connect through OpenAI, Claude, Gemini, and other compatible API routes'
      ),
      icon: <Zap className='size-6' strokeWidth={1.5} />,
    },
    {
      num: '3',
      title: t('Monitor'),
      desc: t('Track usage, costs and performance with real-time analytics'),
      icon: <BarChart3 className='size-6' strokeWidth={1.5} />,
    },
  ]

  return (
    <section className='marketing-band relative z-10 border-t px-6 py-24 md:py-32'>
      <div className='marketing-shell'>
        <AnimateInView className='mb-14 text-center md:mb-16'>
          <p className='marketing-eyebrow'>{t('How It Works')}</p>
          <h2 className='marketing-h2 mt-3'>
            {t('Three steps to get started')}
          </h2>
        </AnimateInView>

        <div className='grid gap-4 md:grid-cols-3'>
          {steps.map((step, i) => (
            <AnimateInView
              key={step.num}
              delay={i * 150}
              animation='fade-up'
              className='marketing-card relative flex flex-col items-center px-6 py-10 text-center'
            >
              <div className='text-muted-foreground flex size-14 items-center justify-center rounded-[var(--marketing-radius)] border border-[var(--marketing-hairline)] bg-[var(--marketing-canvas)]'>
                {step.icon}
              </div>
              <span className='text-muted-foreground mt-5 font-mono text-[11px] tracking-[0.14em] tabular-nums'>
                {`0${step.num}`}
              </span>
              <h3 className='mt-1.5 text-lg font-semibold tracking-[-0.02em]'>
                {step.title}
              </h3>
              <p className='text-muted-foreground mt-2 max-w-[260px] text-sm leading-relaxed'>
                {step.desc}
              </p>
            </AnimateInView>
          ))}
        </div>
      </div>
    </section>
  )
}
