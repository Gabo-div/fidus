import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render } from '@testing-library/react'
import type { ReactNode } from 'react'
import { MemoryRouter, Route, Routes } from 'react-router'
import { vi } from 'vitest'
import { ToastProvider } from '@/components/ui/Toast'

export const stamp = { created_at: '2026-12-11T12:00:00Z', updated_at: '2026-12-11T12:00:00Z' }

export type Call = { method: string; path: string; search: string; body: unknown }

// mockApi answers fetch from a route table ("GET /api/tasks") and records every call.
export function mockApi(routes: Record<string, unknown | ((body: unknown) => Response)>) {
  const calls: Call[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (request: Request) => {
      const url = new URL(request.url)
      const body = ['GET', 'DELETE'].includes(request.method) ? undefined : await request.json().catch(() => undefined)
      calls.push({ method: request.method, path: url.pathname, search: url.search, body })
      const key = `${request.method} ${url.pathname}`
      const hit = routes[key]
      if (typeof hit === 'function') return (hit as (b: unknown) => Response)(body)
      if (hit !== undefined) return Response.json(hit)
      if (request.method === 'DELETE' || key.endsWith('/discard')) return new Response(null, { status: 204 })
      return Response.json({ error: `unmocked ${key}` }, { status: 500 })
    }),
  )
  return calls
}

export function renderAt(path: string, routePath: string, element: ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  return render(
    <QueryClientProvider client={client}>
      <ToastProvider>
        <MemoryRouter initialEntries={[path]}>
          <Routes>
            <Route path={routePath} element={element} />
          </Routes>
        </MemoryRouter>
      </ToastProvider>
    </QueryClientProvider>,
  )
}
