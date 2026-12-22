import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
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

function at(width: number) {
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
