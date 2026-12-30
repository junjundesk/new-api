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
import { CherryStudio } from '@lobehub/icons'
import { Link } from '@tanstack/react-router'
import { ArrowRight, BookOpen, Check } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { useStatus } from '@/hooks/use-status'
import { cn } from '@/lib/utils'

import { HeroTerminalDemo } from '../hero-terminal-demo'

interface HeroProps {
  className?: string
  isAuthenticated?: boolean
}

// Stylized three-dots indicator representing "More"
const MoreIcon = () => (
  <svg
    className='text-muted-foreground/60 group-hover:text-foreground size-6 shrink-0 transition-colors'
    viewBox='0 0 24 24'
    fill='none'
    xmlns='http://www.w3.org/2000/svg'
  >
    <circle cx='6' cy='12' r='2' fill='currentColor' />
    <circle cx='12' cy='12' r='2' fill='currentColor' />
    <circle cx='18' cy='12' r='2' fill='currentColor' />
  </svg>
)

/**
 * Marketing hero — Apple-style centered display composition: one oversized
 * headline with tight tracking, a single supporting line, pill CTAs, then the
 * API demo as the product shot. Nothing is left-aligned here on purpose; the
 * symmetry is what makes the section read as a product page rather than a
 * dashboard.
 */
export function Hero(props: HeroProps) {
  const { t } = useTranslation()
  const { status } = useStatus()
  const docsUrl =
    (status?.docs_link as string | undefined) || 'https://docs.newapi.pro'

  const docsHrefProps = docsUrl.startsWith('http')
    ? {
        render: <a href={docsUrl} target='_blank' rel='noopener noreferrer' />,
      }
    : { render: <Link to={docsUrl} /> }

  return (
    <section
      className={cn(
        'relative z-10 overflow-hidden px-6 pt-20 pb-16 md:pt-28 md:pb-24',
        props.className
      )}
    >
      {/* Hero ambience — the only decorative wash on the page, kept low so the
          headline stays the subject. Driven by marketing tokens so it follows
          the active preset's accent instead of a fixed blue. */}
      <div
        aria-hidden
        className='marketing-hero-ambience pointer-events-none absolute inset-x-0 -top-1/3 -z-10 h-full opacity-45 dark:opacity-30'
      />

      <div className='marketing-shell flex flex-col items-center text-center'>
        <div
          className='marketing-pill landing-animate-rise inline-flex items-center gap-2 px-3.5 py-1.5 text-[12px] font-medium'
          style={{ animationDelay: '0ms' }}
        >
          <span className='relative flex size-1.5'>
            <span className='bg-primary/70 absolute inline-flex h-full w-full animate-ping rounded-full opacity-75' />
            <span className='bg-primary relative inline-flex size-1.5 rounded-full' />
          </span>
          <span className='text-muted-foreground'>
            {t('AI Application Infrastructure Foundation')}
          </span>
        </div>

        <h1
          className='marketing-h1 landing-animate-rise mt-6'
          style={{ animationDelay: '60ms' }}
        >
          {t('Unified API Gateway for')}
          <br />
          <span className='marketing-gradient-text'>
            {t('Vast Range of AI Models')}
          </span>
        </h1>

        <p
          className='marketing-lede landing-animate-rise mt-6 max-w-2xl'
          style={{ animationDelay: '120ms' }}
        >
          {t(
            'Access a vast selection of models via a standard, unified API protocol. Power AI applications, manage digital assets, and connect the Future.'
          )}
        </p>

        <div
          className='landing-animate-rise mt-9 flex flex-wrap items-center justify-center gap-3'
          style={{ animationDelay: '180ms' }}
        >
          {props.isAuthenticated ? (
            <>
              <Button
                className='marketing-btn marketing-btn-primary'
                render={<Link to='/dashboard' />}
              >
                {t('Go to Dashboard')}
                <ArrowRight className='size-4 transition-transform duration-200 group-hover:translate-x-0.5' />
              </Button>
              <Button
                variant='outline'
                className='marketing-btn marketing-btn-ghost'
                {...docsHrefProps}
              >
                <BookOpen className='size-4' />
                {t('Docs')}
              </Button>
            </>
          ) : (
            <>
              <Button
                className='marketing-btn marketing-btn-primary'
                render={<Link to='/sign-up' />}
              >
                {t('Get Started')}
                <ArrowRight className='size-4 transition-transform duration-200 group-hover:translate-x-0.5' />
              </Button>
              <Button
                variant='outline'
                className='marketing-btn marketing-btn-ghost'
                render={<Link to='/pricing' />}
              >
                {t('View Pricing')}
              </Button>
              <Button
                variant='outline'
                className='marketing-btn marketing-btn-ghost'
                {...docsHrefProps}
              >
                <BookOpen className='size-4' />
                {t('Docs')}
              </Button>
            </>
          )}
        </div>

        {/* Trust line — Apple answers the "and?" immediately under the CTA
            rather than leaving it to a footnote. */}
        <ul
          className='landing-animate-rise text-muted-foreground mt-6 flex flex-wrap items-center justify-center gap-x-6 gap-y-2 text-[13px]'
          style={{ animationDelay: '240ms' }}
        >
          {[
            t('Self-host in one command'),
            t('Open source'),
            t('No credit card required'),
          ].map((item) => (
            <li key={item} className='flex items-center gap-1.5'>
              <Check
                className='size-3.5 shrink-0 opacity-70'
                strokeWidth={2.5}
                aria-hidden
              />
              {item}
            </li>
          ))}
        </ul>

        {/* Product shot */}
        <div
          className='landing-animate-rise mt-16 w-full'
          style={{ animationDelay: '300ms' }}
        >
          <HeroTerminalDemo />
        </div>

        {/* Supported applications */}
        <div
          className='landing-animate-rise mt-16 w-full max-w-3xl'
          style={{ animationDelay: '360ms' }}
        >
          <p className='text-muted-foreground text-[12px] tracking-wide'>
            {t(
              'Supports one-click configuration and perfectly adapts to NewAPI multi-protocol configuration.'
            )}
          </p>
          <div className='mt-5 flex flex-wrap items-center justify-center gap-3'>
            <a
              href='https://cherry-ai.com'
              target='_blank'
              rel='noopener noreferrer'
              className='marketing-pill text-muted-foreground hover:text-foreground flex items-center gap-2.5 px-5 py-2.5 text-sm transition-all duration-300 hover:-translate-y-0.5 hover:shadow-md'
            >
              <CherryStudio.Color size={22} className='shrink-0' />
              <span>Cherry Studio</span>
            </a>

            <a
              href='https://ccswitch.io'
              target='_blank'
              rel='noopener noreferrer'
              className='marketing-pill text-muted-foreground hover:text-foreground flex items-center gap-2.5 px-5 py-2.5 text-sm transition-all duration-300 hover:-translate-y-0.5 hover:shadow-md'
            >
              <img
                src='https://ccswitch.io/favicon.png'
                alt='CC Switch'
                className='size-5.5 shrink-0 rounded-md object-contain'
                onError={(e) => {
                  // Fallback to a styled text avatar if the remote favicon
                  // fails to load in sandbox or local environments.
                  e.currentTarget.style.display = 'none'
                  const fallback = e.currentTarget
                    .nextSibling as HTMLElement | null
                  if (fallback) fallback.style.display = 'flex'
                }}
              />
              <span
                style={{ display: 'none' }}
                className='bg-primary/10 text-primary size-5.5 shrink-0 items-center justify-center rounded-md text-[10px] font-bold'
              >
                CC
              </span>
              <span>CC Switch</span>
            </a>

            <div className='marketing-pill text-muted-foreground flex cursor-default items-center gap-2.5 px-5 py-2.5 text-sm'>
              <MoreIcon />
              <span>{t('More Apps')}</span>
            </div>
          </div>
        </div>
      </div>
    </section>
  )
}
