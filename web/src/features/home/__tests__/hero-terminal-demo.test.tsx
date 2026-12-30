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
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { HeroTerminalDemo } from '../components/hero-terminal-demo'

afterEach(() => {
  cleanup()
  vi.useRealTimers()
})

describe('HeroTerminalDemo window chrome', () => {
  it('exposes the endpoint switcher as an accessible tablist', () => {
    render(<HeroTerminalDemo />)

    const tablist = screen.getByRole('tablist', { name: 'API demo' })
    expect(tablist).toBeInTheDocument()
    expect(screen.getAllByRole('tab').length).toBeGreaterThan(1)
    // Exactly one tab carries the selected state at any time.
    expect(
      screen
        .getAllByRole('tab')
        .filter((t) => t.getAttribute('aria-selected') === 'true')
    ).toHaveLength(1)
  })

  it('switches the demo body to the selected endpoint', async () => {
    const { container } = render(<HeroTerminalDemo />)

    const claude = screen.getByRole('tab', { name: 'Claude' })
    await userEvent.click(claude)

    // The demo cross-fades, so the active endpoint updates after the
    // transition delay rather than synchronously on click.
    await waitFor(() =>
      expect(container.querySelector('code')?.textContent).toBe('/v1/messages')
    )
    expect(claude).toHaveAttribute('aria-selected', 'true')
  })

  it('keeps the window surface tokenized instead of a hardcoded shell color', () => {
    const { container } = render(<HeroTerminalDemo />)

    const panel = container.querySelector(
      '[data-slot="hero-terminal-demo"] > div'
    )
    expect(panel).toHaveClass('marketing-window')
    // The previous implementation hardcoded a dark navy panel, which ignored
    // every non-default theme preset.
    expect(panel?.getAttribute('class')).not.toContain('bg-[#0b0f17]')
  })
})
