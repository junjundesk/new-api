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
import {
  Code,
  DollarSign,
  Gauge,
  Globe,
  HeartHandshake,
  Shield,
  Users,
  Zap,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { AnimateInView } from '@/components/animate-in-view'
import { cn } from '@/lib/utils'

interface FeaturesProps {
  className?: string
}

/**
 * Marketing feature bento. The grid is 6 columns so cards can vary width
 * without a bespoke layout per breakpoint; each card carries its own proof
 * element (model chips, a status mark, a flow row) so the section persuades
 * with evidence instead of adjective copy alone.
 */
export function Features(props: FeaturesProps) {
  const { t } = useTranslation()

  const features = [
    {
      id: 'fast',
      title: t('Lightning Fast'),
      desc: t(
        'Optimized network architecture ensures millisecond response times'
      ),
      span: 'md:col-span-4',
      icon: <Zap className='size-5' strokeWidth={1.75} />,
      visual: (
        <div className='mt-6 grid grid-cols-3 gap-2'>
          {['OpenAI', 'Claude', 'Gemini', 'DeepSeek', 'Qwen', 'Llama'].map(
            (name) => (
              <div
                key={name}
                className='text-muted-foreground flex items-center justify-center rounded-[var(--marketing-radius-sm)] border border-[var(--marketing-hairline)] bg-[var(--marketing-canvas)] px-3 py-2.5 text-xs transition-colors duration-300 hover:border-[var(--marketing-accent)] hover:text-[var(--marketing-accent-ink)]'
              >
                {name}
              </div>
            )
          )}
        </div>
      ),
    },
    {
      id: 'secure',
      title: t('Secure & Reliable'),
      desc: t(
        'Enterprise-grade security with comprehensive permission management'
      ),
      span: 'md:col-span-2',
      icon: <Shield className='size-5' strokeWidth={1.75} />,
      visual: (
        <div className='mt-6 flex items-center justify-center'>
          <div className='relative'>
            <div className='flex size-16 items-center justify-center rounded-[var(--marketing-radius)] border border-[var(--marketing-hairline)] bg-[var(--marketing-canvas)]'>
              <Shield className='size-7 opacity-80' strokeWidth={1.5} />
            </div>
            <div className='bg-primary text-primary-foreground absolute -top-1.5 -right-1.5 flex size-5 items-center justify-center rounded-full'>
              <svg
                className='size-3'
                fill='none'
                viewBox='0 0 24 24'
                stroke='currentColor'
                strokeWidth={3}
                aria-hidden
              >
                <path
                  strokeLinecap='round'
                  strokeLinejoin='round'
                  d='m4.5 12.75 6 6 9-13.5'
                />
              </svg>
            </div>
          </div>
        </div>
      ),
    },
    {
      id: 'global',
      title: t('Global Coverage'),
      desc: t('Multi-region deployment for stable global access'),
      span: 'md:col-span-2',
      icon: <Globe className='size-5' strokeWidth={1.75} />,
      visual: (
        <div className='mt-6 space-y-2.5'>
          {[t('Load Balancing'), t('Rate Limiting'), t('Cost Tracking')].map(
            (step, i) => (
              <div key={step} className='flex items-center gap-2.5'>
                <div
                  className={cn(
                    'flex size-6 items-center justify-center rounded-full text-[10px] font-semibold tabular-nums',
                    i === 1
                      ? 'bg-primary text-primary-foreground'
                      : 'border-[var(--marketing-hairline)] text-muted-foreground border'
                  )}
                >
                  {i + 1}
                </div>
                <span className='text-muted-foreground text-xs'>{step}</span>
                <div className='h-px flex-1 bg-[var(--marketing-hairline)]' />
              </div>
            )
          )}
        </div>
      ),
    },
    {
      id: 'developer',
      title: t('Developer Friendly'),
      desc: t('Compatible API routes for common AI application workflows'),
      span: 'md:col-span-4',
      icon: <Code className='size-5' strokeWidth={1.75} />,
      visual: (
        <div className='mt-6 flex flex-wrap items-center gap-4'>
          <div className='flex -space-x-2'>
            {['API', 'SDK', 'CLI', 'Docs'].map((n) => (
              <div
                key={n}
                className='text-muted-foreground flex size-9 items-center justify-center rounded-full border-2 border-[var(--marketing-elevated)] bg-[var(--marketing-canvas)] text-[9px] font-semibold'
              >
                {n}
              </div>
            ))}
          </div>
          <div className='text-muted-foreground flex items-center gap-1.5 text-xs'>
            <Code className='size-3.5' />
            {t('Multi-protocol Compatible')}
          </div>
        </div>
      ),
    },
  ]

  const additionalFeatures = [
    {
      icon: <Gauge className='size-5' strokeWidth={1.75} />,
      title: t('High Performance'),
      desc: t('Support for high concurrency with automatic load balancing'),
    },
    {
      icon: <DollarSign className='size-5' strokeWidth={1.75} />,
      title: t('Transparent Billing'),
      desc: t('Pay-as-you-go with real-time usage monitoring'),
    },
    {
      icon: <Users className='size-5' strokeWidth={1.75} />,
      title: t('Team Collaboration'),
      desc: t('Multi-user management with flexible permission allocation'),
    },
    {
      icon: <HeartHandshake className='size-5' strokeWidth={1.75} />,
      title: t('Open Source'),
      desc: t('Community driven, self-hosted, and extensible'),
    },
  ]

  return (
    <section
      className={cn('relative z-10 px-6 py-24 md:py-32', props.className)}
    >
      <div className='marketing-shell'>
        <AnimateInView className='mb-14 text-center md:mb-16'>
          <p className='marketing-eyebrow'>{t('Core Features')}</p>
          <h2 className='marketing-h2 mt-3'>
            {t('Built for developers,')}
            <br className='hidden sm:block' /> {t('designed for scale')}
          </h2>
        </AnimateInView>

        <div className='grid grid-cols-1 gap-4 md:grid-cols-6'>
          {features.map((f, i) => (
            <AnimateInView
              key={f.id}
              delay={i * 100}
              animation='fade-up'
              className={cn('marketing-card-interactive p-7 md:p-8', f.span)}
            >
              <div className='flex size-11 items-center justify-center rounded-[var(--marketing-radius-sm)] bg-[var(--marketing-accent-soft)] text-[var(--marketing-accent-ink)]'>
                {f.icon}
              </div>
              <h3 className='marketing-h3 mt-5'>{f.title}</h3>
              <p className='marketing-body mt-2'>{f.desc}</p>
              {f.visual}
            </AnimateInView>
          ))}
        </div>

        <div className='mt-6 grid grid-cols-2 gap-4 md:grid-cols-4'>
          {additionalFeatures.map((f, i) => (
            <AnimateInView
              key={f.title}
              delay={i * 100}
              animation='fade-up'
              className='marketing-card p-6'
            >
              <div className='text-muted-foreground'>{f.icon}</div>
              <h3 className='mt-4 text-[15px] font-semibold tracking-[-0.01em]'>
                {f.title}
              </h3>
              <p className='text-muted-foreground mt-1.5 text-[13px] leading-relaxed'>
                {f.desc}
              </p>
            </AnimateInView>
          ))}
        </div>
      </div>
    </section>
  )
}
