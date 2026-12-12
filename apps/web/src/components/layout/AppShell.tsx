import { Suspense, useEffect, useState } from 'react'
import { Outlet, useNavigate } from 'react-router'
import { Skeleton } from '@/components/ui/Empty'
import { useHotkeys } from '@/hooks/useHotkeys'
import { useStoredState } from '@/hooks/useStoredState'
import { CommandPalette } from './CommandPalette'
import { Sidebar } from './Sidebar'

const narrow = () => typeof window.matchMedia === 'function' && window.matchMedia('(max-width: 767px)').matches

export function AppShell() {
  const [collapsed, setCollapsed] = useStoredState('fidus.sidebar.collapsed', narrow())
  const [palette, setPalette] = useState(false)
  const navigate = useNavigate()

  useEffect(() => {
    if (narrow()) setCollapsed(true)
  }, [setCollapsed])

  useHotkeys({
    'mod+b': () => setCollapsed((c) => !c),
    'mod+k': () => setPalette(true),
    c: () => navigate('/board?new=1'),
  })

  return (
    <div className="flex min-h-svh bg-canvas text-ink">
      <a
        href="#contenido"
        className="sr-only focus:not-sr-only focus:fixed focus:top-3 focus:left-3 focus:z-50 focus:rounded-lg focus:bg-ink focus:px-3 focus:py-2 focus:text-canvas"
      >
        Skip to content
      </a>
      <div className="sticky top-0 h-svh self-start overflow-y-auto">
        <Sidebar collapsed={collapsed} onToggle={() => setCollapsed((c) => !c)} onSearch={() => setPalette(true)} />
      </div>
      <main id="contenido" className="min-w-0 flex-1 rounded-l-[20px] border-l border-[#1E1E1E] bg-surface">
        <Suspense fallback={<PageSkeleton />}>
          <Outlet />
        </Suspense>
      </main>
      <CommandPalette open={palette} onClose={() => setPalette(false)} />
    </div>
  )
}

function PageSkeleton() {
  return (
    <div className="flex flex-col gap-4 p-7" aria-busy="true" aria-label="Loading">
      <Skeleton className="h-7 w-40" />
      <Skeleton className="h-28" />
      <Skeleton className="h-72" />
    </div>
  )
}
