import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes } from 'react-router'
import { ToastProvider } from '@/components/ui/Toast'
import { mockApi } from '@/test/render'
import { AppShell } from './AppShell'

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
})

function at(width: number, routes: Record<string, unknown> = {}) {
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: query.includes('max-width: 767px') ? width <= 767 : false,
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
  }))
  mockApi({
    'GET /api/me': { username: 'owner' },
    'GET /api/tasks': { tasks: [] },
    'GET /api/facts': { facts: [] },
    'GET /api/health': { checks: [], errors: 0 },
    'GET /api/integrations': { enabled: false, paused: false, integrations: [] },
    ...routes,
  })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  render(
    <QueryClientProvider client={client}>
      <ToastProvider>
        <MemoryRouter initialEntries={['/']}>
          <Routes>
            <Route element={<AppShell />}>
              <Route path="/" element={<p>Overview page</p>} />
              <Route path="/board" element={<p>Board page</p>} />
            </Route>
          </Routes>
        </MemoryRouter>
      </ToastProvider>
    </QueryClientProvider>,
  )
}

describe('The menu on a phone', () => {
  it('hides behind a menu button and slides in over the page', async () => {
    at(390)
    expect(screen.queryByRole('navigation', { name: 'Principal' })).not.toBeInTheDocument()
    const open = screen.getByRole('button', { name: 'Open the menu' })
    expect(open).toHaveAttribute('aria-expanded', 'false')

    await userEvent.click(open)
    const nav = screen.getByRole('navigation', { name: 'Principal' })
    expect(open).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByRole('link', { name: 'Overview' })).toHaveFocus()
    expect(screen.getByText('Fidus reads your sources and suggests. It never sends from your accounts or deletes anything.')).toBeInTheDocument()
    expect(screen.getByRole('main')).toHaveAttribute('inert')
    expect(nav).toBeInTheDocument()

    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('navigation', { name: 'Principal' })).not.toBeInTheDocument()
    expect(open).toHaveFocus()
    expect(screen.getByRole('main')).not.toHaveAttribute('inert')
  })

  it('closes after choosing a page', async () => {
    at(390)
    await userEvent.click(screen.getByRole('button', { name: 'Open the menu' }))
    await userEvent.click(screen.getByRole('link', { name: /Board/ }))
    expect(await screen.findByText('Board page')).toBeInTheDocument()
    expect(screen.queryByRole('navigation', { name: 'Principal' })).not.toBeInTheDocument()
  })

  it('closes when tapping outside it', async () => {
    at(390)
    await userEvent.click(screen.getByRole('button', { name: 'Open the menu' }))
    await userEvent.click(screen.getByRole('button', { name: 'Close the menu' }))
    expect(screen.queryByRole('navigation', { name: 'Principal' })).not.toBeInTheDocument()
  })
})

describe('The menu on a wide screen', () => {
  it('stays beside the page and folds into a rail', async () => {
    at(1280)
    expect(screen.getByRole('navigation', { name: 'Principal' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Open the menu' })).not.toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Collapse the menu' }))
    expect(screen.getByRole('button', { name: 'Expand the menu' })).toBeInTheDocument()
  })
})

describe('The menu', () => {
  it('links to Access right after Outputs', async () => {
    at(1280)
    const nav = await screen.findByRole('navigation', { name: 'Principal' })
    const links = Array.from(nav.querySelectorAll('a')).map((a) => a.getAttribute('href'))
    expect(links.indexOf('/access')).toBe(links.indexOf('/outputs') + 1)
  })
})

describe('The read-only note', () => {
  const never = 'Fidus reads your sources and suggests. It never sends from your accounts or deletes anything.'
  const allowed = "Fidus's agents never send. Integrations you created can, within what you allowed."
  // An integration that asked for `asks` and was granted `has` on one account.
  const integration = (asks: string[], has: string[]) => ({
    id: 1,
    name: 'Helper',
    manifest: { description: '', commands: [], capabilities: asks },
    paused: false,
    pause_reason: '',
    limits: { per_minute: 20, per_day: 500, per_chat_minute: 10, new_chats_per_hour: 5 },
    grants: [{ source_id: 2, all_chats: true, chats: [], capabilities: has, commands_from: 'owner', people: [], ask_first: true }],
    keys: [],
    created_at: '2026-12-11T12:00:00Z',
  })
  const receives = ['events.messages', 'media.read']

  it('claims nothing about sending when the integrations cannot be read', async () => {
    at(1280, { 'GET /api/integrations': () => Response.json({ error: 'internal error' }, { status: 500 }) })
    expect(await screen.findByText("Fidus's agents never send from your accounts.")).toBeInTheDocument()
    expect(screen.queryByText(never)).not.toBeInTheDocument()
    expect(screen.queryByText(allowed)).not.toBeInTheDocument()
    expect(screen.queryByText('Read-only')).not.toBeInTheDocument()
  })

  it.each([
    { when: 'the feature is off', enabled: false, list: [], sends: false },
    { when: 'there is none', enabled: true, list: [], sends: false },
    { when: 'one only receives', enabled: true, list: [integration(receives, receives)], sends: false },
    { when: 'one asks to reply and was not granted it', enabled: true, list: [integration(['send.reply'], receives)], sends: false },
    { when: 'one no longer asks for what it was granted', enabled: true, list: [integration(receives, ['send.start'])], sends: false },
    { when: 'one may reply', enabled: true, list: [integration(['send.reply'], ['send.reply'])], sends: true },
    { when: 'one may start conversations', enabled: true, list: [integration(['send.start'], ['send.start'])], sends: true },
    { when: 'one may react', enabled: true, list: [integration(['react'], ['react'])], sends: true },
    { when: 'one may delete its messages', enabled: true, list: [integration(['own.edit'], ['own.edit'])], sends: true },
  ])('says who can send when $when', async ({ enabled, list, sends }) => {
    at(1280, { 'GET /api/integrations': { enabled, paused: false, integrations: list } })
    // The integrations are read with the rest of the menu; wait for the answer before looking.
    await waitFor(() => expect(fetch).toHaveBeenCalledWith(expect.objectContaining({ url: expect.stringContaining('/api/integrations') })))
    if (sends) {
      expect(await screen.findByText(allowed)).toBeInTheDocument()
      expect(screen.getByRole('link', { name: 'See what they can do' })).toHaveAttribute('href', '/integrations')
      expect(screen.queryByText(never)).not.toBeInTheDocument()
    } else {
      await new Promise((r) => setTimeout(r, 0))
      expect(screen.getByText(never)).toBeInTheDocument()
      expect(screen.queryByText(allowed)).not.toBeInTheDocument()
    }
  })
})
