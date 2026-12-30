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
import '@testing-library/jest-dom/vitest'
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { PublicLayout } from '../components/public-layout'
import { MARKETING_SURFACE_CLASS } from '../constants'

// PublicHeader reaches for status/config/notification hooks and the router.
// This suite only cares about the shell PublicLayout owns, so the header is
// stubbed to keep the assertions on the surface contract.
vi.mock('../components/public-header', () => ({
  PublicHeader: () => <div data-testid='public-header' />,
}))

afterEach(() => {
  cleanup()
  vi.clearAllMocks()
})

describe('PublicLayout marketing surface', () => {
  it('marks the unauthenticated shell with the marketing surface class', () => {
    const { container } = render(
      <PublicLayout>
        <p>page body</p>
      </PublicLayout>
    )

    const shell = container.firstElementChild
    expect(shell).toHaveClass(MARKETING_SURFACE_CLASS)
    expect(screen.getByText('page body')).toBeInTheDocument()
  })

  it('keeps the surface class when the page opts out of the main container', () => {
    const { container } = render(
      <PublicLayout showMainContainer={false}>
        <p>full-bleed body</p>
      </PublicLayout>
    )

    expect(container.firstElementChild).toHaveClass(MARKETING_SURFACE_CLASS)
  })

  it('wraps children in main with the marketing shell width only by default', () => {
    const withContainer = render(
      <PublicLayout>
        <p>contained</p>
      </PublicLayout>
    )
    const main = withContainer.container.querySelector('main')
    expect(main).not.toBeNull()
    expect(main).toHaveClass('marketing-shell')

    withContainer.rerender(
      <PublicLayout showMainContainer={false}>
        <p>full-bleed</p>
      </PublicLayout>
    )
    // Full-bleed pages (home hero, pricing, rankings) own their own width, so
    // the layout must not inject a second container.
    expect(withContainer.container.querySelector('main')).toBeNull()
    expect(withContainer.getByText('full-bleed')).toBeInTheDocument()
  })
})
