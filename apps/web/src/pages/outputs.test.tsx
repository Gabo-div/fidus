import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Output } from '@/api/types/outputs'
import { mockApi, renderAt, stamp } from '@/test/render'
import OutputsPage from './OutputsPage'

afterEach(() => vi.unstubAllGlobals())

const phone: Output = {
  id: 1,
  name: 'Phone',
  kind: 'telegram',
  enabled: true,
  times: ['08:00', '18:00'],
  days: [1, 2, 3, 4, 5],
  status: 'connected',
  account: '@fidus_bot',
  last_error: '',
  ...stamp,
}

describe('OutputsPage', () => {
  it('lists outputs with their schedule and sends one now', async () => {
    const calls = mockApi({ 'GET /api/outputs': { outputs: [phone] }, 'POST /api/outputs/1/send': () => new Response(null, { status: 204 }) })
    renderAt('/outputs', '/outputs', <OutputsPage />)
    const row = await screen.findByRole('listitem', { name: 'Phone' })
    expect(within(row).getByText('@fidus_bot')).toBeInTheDocument()
    expect(within(row).getByText('08:00, 18:00 · Weekdays')).toBeInTheDocument()
    await userEvent.click(within(row).getByRole('button', { name: 'Send Phone now' }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', path: '/api/outputs/1/send' }))
    expect(await screen.findByText('Summary sent to Phone')).toBeInTheDocument()
  })

  it('pauses an output', async () => {
    const calls = mockApi({ 'GET /api/outputs': { outputs: [phone] }, 'PATCH /api/outputs/1': { ...phone, enabled: false } })
    renderAt('/outputs', '/outputs', <OutputsPage />)
    await userEvent.click(await screen.findByRole('switch', { name: 'Phone on' }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'PATCH', path: '/api/outputs/1', body: { enabled: false } }))
  })

  it('adds a bot output and links it with Start', async () => {
    let linked = false
    const pending: Output = { ...phone, id: 2, name: 'Morning', enabled: false, status: 'pending', times: ['07:30'], days: [0, 1, 2, 3, 4, 5, 6] }
    const calls = mockApi({
      'GET /api/outputs': { outputs: [] },
      'POST /api/outputs': pending,
      'GET /api/outputs/2/link': () => Response.json(linked ? { status: 'connected' } : { status: 'pending', url: 'https://t.me/fidus_bot?start=abc' }),
    })
    renderAt('/outputs', '/outputs', <OutputsPage />)
    await userEvent.click((await screen.findAllByRole('button', { name: 'Add output' }))[0])
    const dialog = await screen.findByRole('dialog', { name: 'New output' })
    await userEvent.type(within(dialog).getByLabelText('Name'), 'Morning')
    await userEvent.type(within(dialog).getByLabelText('Bot token'), '1:good')
    const first = within(dialog).getByLabelText('Time 1')
    await userEvent.clear(first)
    await userEvent.type(first, '07:30')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save output' }))
    expect(calls).toContainEqual(
      expect.objectContaining({
        method: 'POST',
        path: '/api/outputs',
        body: { name: 'Morning', token: '1:good', times: ['07:30'], days: [0, 1, 2, 3, 4, 5, 6] },
      }),
    )

    const link = await screen.findByRole('dialog', { name: 'Link @fidus_bot' })
    expect(await within(link).findByRole('link', { name: /Open @fidus_bot/ })).toHaveAttribute('href', 'https://t.me/fidus_bot?start=abc')
    linked = true
    expect(await screen.findByText('Morning is linked', {}, { timeout: 4000 })).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  })

  it('edits the schedule: times and days', async () => {
    const calls = mockApi({ 'GET /api/outputs': { outputs: [phone] }, 'PATCH /api/outputs/1': phone })
    renderAt('/outputs', '/outputs', <OutputsPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Edit Phone' }))
    const dialog = await screen.findByRole('dialog', { name: 'Edit Phone' })
    expect(within(dialog).queryByLabelText('Bot token')).not.toBeInTheDocument()
    await userEvent.click(within(dialog).getByRole('button', { name: 'Remove time 2' }))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Add time' }))
    const added = within(dialog).getByLabelText('Time 2')
    await userEvent.clear(added)
    await userEvent.type(added, '21:15')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Saturday' }))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save output' }))
    expect(calls).toContainEqual(
      expect.objectContaining({ method: 'PATCH', path: '/api/outputs/1', body: { name: 'Phone', times: ['08:00', '21:15'], days: [1, 2, 3, 4, 5, 6] } }),
    )
  })

  it('explains a rejected token', async () => {
    mockApi({ 'GET /api/outputs': { outputs: [] }, 'POST /api/outputs': () => Response.json({ error: 'Telegram rejected that bot token' }, { status: 422 }) })
    renderAt('/outputs', '/outputs', <OutputsPage />)
    await userEvent.click((await screen.findAllByRole('button', { name: 'Add output' }))[0])
    const dialog = await screen.findByRole('dialog', { name: 'New output' })
    await userEvent.type(within(dialog).getByLabelText('Name'), 'X')
    await userEvent.type(within(dialog).getByLabelText('Bot token'), 'nope')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save output' }))
    expect(await within(dialog).findByText('Telegram rejected that bot token')).toBeInTheDocument()
  })
})
