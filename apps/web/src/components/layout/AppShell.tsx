import { Menu, Search } from 'lucide-react'
import { Suspense, useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { Outlet, useNavigate } from 'react-router'
import { Logo } from '@/components/brand/Logo'
import { Skeleton } from '@/components/ui/Empty'
import { useHotkeys } from '@/hooks/useHotkeys'
import { useApprovalAlerts, useTaskAlerts } from '@/hooks/useTaskAlerts'
import { useStoredState } from '@/hooks/useStoredState'
import { CommandPalette } from './CommandPalette'
import { Sidebar } from './Sidebar'

const PHONE = '(max-width: 767px)'
const phone = () => typeof window.matchMedia === 'function' && window.matchMedia(PHONE).matches
const watchPhone = (change: () => void) => {
  if (typeof window.matchMedia !== 'function') return () => {}
  const query = window.matchMedia(PHONE)
  query.addEventListener('change', change)
  return () => query.removeEventListener('change', change)
}

export function AppShell() {
  const narrow = useSyncExternalStore(watchPhone, phone)
  const [collapsed, setCollapsed] = useStoredState('fidus.sidebar.collapsed', false)
  const [drawer, setDrawer] = useState(false)
  const [palette, setPalette] = useState(false)
  const navigate = useNavigate()
  const menuButton = useRef<HTMLButtonElement>(null)
  const menu = useRef<HTMLDivElement>(null)
  const open = narrow && drawer
  useTaskAlerts()
  useApprovalAlerts()

  useHotkeys({
    'mod+b': () => (narrow ? setDrawer((d) => !d) : setCollapsed((c) => !c)),
    'mod+k': () => setPalette(true),
    c: () => navigate('/board?new=1'),
  })

  useEffect(() => {
    if (!open) return
    const node = menu.current!
    node.querySelector<HTMLElement>('a[aria-current="page"]')?.focus()
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setDrawer(false)
    }
    document.addEventListener('keydown', onKey)
    const button = menuButton.current
    return () => {
      document.removeEventListener('keydown', onKey)
      button?.focus()
    }
  }, [open])

  const search = () => {
    setDrawer(false)
    setPalette(true)
  }

  return (
    <div className="flex min-h-svh flex-col bg-canvas text-ink md:flex-row">
      <a
        href="#contenido"
        className="sr-only focus:not-sr-only focus:fixed focus:top-3 focus:left-3 focus:z-50 focus:rounded-lg focus:bg-ink focus:px-3 focus:py-2 focus:text-canvas"
      >
        Skip to content
      </a>
      {narrow ? (
        <>
          <header inert={open} className="sticky top-0 z-30 flex h-14 shrink-0 items-center gap-2 border-b border-[#1E1E1E] bg-canvas/95 px-3 backdrop-blur">
            <button
              ref={menuButton}
              type="button"
              aria-label="Open the menu"
              aria-expanded={open}
              aria-controls="menu"
              onClick={() => setDrawer(true)}
              className="flex size-10 items-center justify-center rounded-xl text-[#B8B8B8] hover:bg-[#1C1C1C] hover:text-ink"
            >
              <Menu aria-hidden className="size-5" strokeWidth={1.8} />
            </button>
            <Logo size={26} />
            <span className="flex-1 text-[15px] font-semibold tracking-[-0.01em]">Fidus</span>
            <button
              type="button"
              aria-label="Search"
              onClick={search}
              className="flex size-10 items-center justify-center rounded-xl text-[#B8B8B8] hover:bg-[#1C1C1C] hover:text-ink"
            >
              <Search aria-hidden className="size-[18px]" strokeWidth={1.8} />
            </button>
          </header>
          {open && (
            <div className="fixed inset-0 z-40">
              <div aria-hidden className="absolute inset-0 bg-black/60 animate-[fade_120ms_ease-out]" onClick={() => setDrawer(false)} />
              <div
                ref={menu}
                id="menu"
                className="absolute inset-y-0 left-0 max-w-[85vw] overflow-y-auto shadow-[0_30px_80px_rgba(0,0,0,0.6)] animate-[drawer_180ms_ease-out]"
              >
                <Sidebar drawer collapsed={false} onToggle={() => setDrawer(false)} onSearch={search} onNavigate={() => setDrawer(false)} />
              </div>
            </div>
          )}
        </>
      ) : (
        <div className="sticky top-0 h-svh self-start overflow-y-auto">
          <Sidebar collapsed={collapsed} onToggle={() => setCollapsed((c) => !c)} onSearch={() => setPalette(true)} />
        </div>
      )}
      <main id="contenido" inert={open} className="min-w-0 flex-1 bg-surface md:rounded-l-[20px] md:border-l md:border-[#1E1E1E]">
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
    <div className="flex flex-col gap-4 p-4 md:p-7" aria-busy="true" aria-label="Loading">
      <Skeleton className="h-7 w-40" />
      <Skeleton className="h-28" />
      <Skeleton className="h-72" />
    </div>
  )
}
