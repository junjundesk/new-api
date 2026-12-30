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
import { Link } from '@tanstack/react-router'
import { ArrowRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { AnimateInView } from '@/components/animate-in-view'
import { Button } from '@/components/ui/button'

interface CTAProps {
  className?: string
  isAuthenticated?: boolean
}

export function CTA(props: CTAProps) {
  const { t } = useTranslation()

  if (props.isAuthenticated) {
    return null
  }

  return (
    <section className='relative z-10 overflow-hidden px-6 py-28 md:py-36'>
      {/* Single soft wash behind the closing ask; no mesh, no grid pattern. */}
      <div
        aria-hidden
        className='marketing-hero-ambience pointer-events-none absolute inset-0 -z-10 opacity-40 dark:opacity-25'
      />

      <AnimateInView
        className='marketing-shell flex flex-col items-center text-center'
        animation='fade-up'
      >
        <h2 className='marketing-h2'>
          {t('Ready to simplify')}
          <br />
          <span className='marketing-gradient-text'>
            {t('your AI integration?')}
          </span>
        </h2>
        <p className='marketing-lede mt-5 max-w-xl'>
          {t(
            'Deploy your own gateway and start routing requests through your configured upstream services.'
          )}
        </p>
        <div className='mt-9 flex flex-wrap items-center justify-center gap-3'>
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
        </div>
      </AnimateInView>
    </section>
  )
}
