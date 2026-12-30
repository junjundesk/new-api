import '@testing-library/jest-dom/vitest'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import i18next from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { SettingsPageProvider } from '@/features/system-settings/components/settings-page-context'
import { api } from '@/lib/api'

import BackupSection from '..'
import type { BackupConfig } from '../api'

vi.mock('@/features/system-settings/components/form-navigation-guard', () => ({
  FormNavigationGuard: () => null,
}))
vi.mock('@/lib/api', () => ({ api: { request: vi.fn() } }))
vi.mock('@/features/auth/secure-verification', () => ({
  useSecureVerification: () => ({ open: false, startVerification: vi.fn() }),
  SecureVerificationDialog: () => null,
}))
const i18n = i18next.createInstance()
await i18n.init({ lng: 'en', resources: { en: { translation: {} } } })

const settings = {
  endpoint: 'https://example.org/dav/',
  directory: '/backup/',
  username: 'alice',
  enabled: false,
  daily_time: '03:00',
  interval_hours: 0,
  keep: 7,
  include_logs: false,
  notify_failure: true,
}

function renderBackup(config: Partial<BackupConfig> = {}, running = false) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  const actions = document.createElement('div')
  document.body.append(actions)
  vi.mocked(api.request).mockImplementation(async (req) => {
    let data: unknown = null
    if (req.url === '/api/backup/config' && req.method === 'GET') {
      data = {
        settings,
        has_password: true,
        needs_resave: false,
        database: 'sqlite',
        log_database: 'sqlite',
        separate_logs: true,
        timezone: 'UTC',
        ...config,
      }
    }
    if (req.url === '/api/backup/status') {
      data = {
        latest: running ? { status: 'running', state: { progress: 50 } } : null,
        next_run_at: 0,
        last_success_at: 0,
      }
    }
    if (req.url === '/api/backup/files') data = []
    if (req.url === '/api/backup/run') data = { created: true }
    return {
      data: { success: true, data },
      headers: {},
      status: 200,
      statusText: 'OK',
      config: { headers: {} },
    }
  })
  render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <SettingsPageProvider actionsContainer={actions}>
          <BackupSection />
        </SettingsPageProvider>
      </I18nextProvider>
    </QueryClientProvider>
  )
  return client
}

beforeEach(() => vi.clearAllMocks())
afterEach(() => {
  cleanup()
  document.body.replaceChildren()
})

describe('WebDAV backups', () => {
  it('requires a new password for a different server and never caches it as mutation variables', async () => {
    const client = renderBackup()
    const endpoint = await screen.findByLabelText('WebDAV URL')
    const password = screen.getByLabelText('WebDAV password')
    expect(password).toHaveValue('')
    fireEvent.change(endpoint, {
      target: { value: 'https://second.example.org/dav/' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Test connection' }))
    expect(
      await screen.findByText(
        'Enter the WebDAV password for this server and account.'
      )
    ).toBeInTheDocument()
    expect(api.request).not.toHaveBeenCalledWith(
      expect.objectContaining({ url: '/api/backup/test' })
    )
    fireEvent.change(password, { target: { value: 'test-password' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }))
    await waitFor(() =>
      expect(api.request).toHaveBeenCalledWith(
        expect.objectContaining({
          url: '/api/backup/config',
          method: 'PUT',
          data: expect.objectContaining({
            endpoint: 'https://second.example.org/dav/',
            password: 'test-password',
          }),
        })
      )
    )
    await waitFor(() => expect(password).toHaveValue(''))
    expect(
      client
        .getMutationCache()
        .getAll()
        .map((m) => m.state.variables)
    ).toEqual(['save'])
  })
  it('does not use a stale destination for manual backup when the directory is edited', async () => {
    renderBackup()
    const run = await screen.findByRole('button', { name: 'Back up now' })
    const directory = screen.getByLabelText('Remote directory')
    expect(run).toBeEnabled()
    fireEvent.change(directory, { target: { value: '/unsaved/' } })
    expect(run).toBeDisabled()
    fireEvent.click(screen.getByRole('button', { name: 'Reset' }))
    expect(directory).toHaveValue('/backup/')
    expect(run).toBeEnabled()
    fireEvent.click(run)
    await waitFor(() =>
      expect(api.request).toHaveBeenCalledWith(
        expect.objectContaining({ url: '/api/backup/run', method: 'POST' })
      )
    )
  })
  it('asks for a single settings save before switching a legacy site to unencrypted backups', async () => {
    renderBackup({ needs_resave: true })
    expect(
      await screen.findByRole('button', { name: 'Back up now' })
    ).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Save Changes' })).toBeEnabled()
    expect(screen.getByText(/Save your settings once/)).toBeInTheDocument()
  })
  it('prevents duplicate runs and shows progress when a task is running', async () => {
    renderBackup({}, true)
    expect(
      await screen.findByRole('button', { name: 'Backing up…' })
    ).toBeDisabled()
    expect(screen.getByText('50%')).toBeInTheDocument()
  })
  it('lets a configured site back up without key setup and warns about unencrypted files', async () => {
    renderBackup({ log_database: 'clickhouse' })
    expect(
      await screen.findByRole('button', { name: 'Back up now' })
    ).toBeEnabled()
    expect(
      screen.queryByText(/BACKUP_AGE_RECIPIENT|CRYPTO_SECRET/)
    ).not.toBeInTheDocument()
    expect(screen.getByText(/not encrypted/)).toBeInTheDocument()
    expect(
      screen.queryByRole('switch', { name: /Include independent/ })
    ).not.toBeInTheDocument()
    expect(screen.getByText(/ClickHouse/)).toBeInTheDocument()
  })
})
