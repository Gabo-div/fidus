import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Report } from '@/api/types/health'
import { mockApi, renderAt } from '@/test/render'
import HealthPage from './HealthPage'

afterEach(() => vi.unstubAllGlobals())

const report: Report = {
  issues: [
    {
      area: 'settings',
      severity: 'error',
      subject: 'GOOGLE_CLIENT_ID',
      message: 'Gmail sources cannot connect: GOOGLE_CLIENT_ID missing.',
      fix: 'Create an OAuth client.',
      link: '',
    },
    {
      area: 'sources',
      severity: 'warning',
      subject: 'Family WhatsApp',
      message: 'It has no agent, so it is never read.',
      fix: 'Choose an agent.',
      link: '/sources',
    },
    { area: 'outputs', severity: 'info', subject: 'Phone', message: 'It is paused.', fix: 'Turn it on in Outputs.', link: '/outputs' },
  ],
  errors: 1,
  warnings: 1,
  checked_at: '2026-12-12T12:00:00Z',
}

describe('HealthPage', () => {
  it('groups the problems by area, worst first, with how to fix them', async () => {
    mockApi({ 'GET /api/health/checks': report })
    renderAt('/health', '/health', <HealthPage />)
    expect(await screen.findByText('1 error and 1 warning')).toBeInTheDocument()
    const settings = screen.getByRole('region', { name: 'Settings' })
    expect(within(settings).getByText('GOOGLE_CLIENT_ID')).toBeInTheDocument()
    expect(within(settings).getByText('Create an OAuth client.')).toBeInTheDocument()
    const sources = screen.getByRole('region', { name: 'Sources' })
    expect(within(sources).getByRole('link', { name: /Open Sources/ })).toHaveAttribute('href', '/sources')
    expect(screen.queryByRole('region', { name: 'Agents' })).not.toBeInTheDocument()
  })

  it('checks again on demand', async () => {
    const calls = mockApi({ 'GET /api/health/checks': report })
    renderAt('/health', '/health', <HealthPage />)
    await screen.findByText('1 error and 1 warning')
    await userEvent.click(screen.getByRole('button', { name: 'Check again' }))
    expect(calls.filter((c) => c.path === '/api/health/checks').length).toBeGreaterThan(1)
  })

  it('says when everything is fine', async () => {
    mockApi({ 'GET /api/health/checks': { ...report, issues: [], errors: 0, warnings: 0 } })
    renderAt('/health', '/health', <HealthPage />)
    expect(await screen.findByText('Everything is set up')).toBeInTheDocument()
  })
})
