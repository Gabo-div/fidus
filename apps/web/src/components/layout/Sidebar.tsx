import {
  Blocks,
  BookMarked,
  Bot,
  Cable,
  HeartPulse,
  KeyRound,
  LayoutGrid,
  LogOut,
  MessagesSquare,
  PanelLeft,
  Search,
  Send,
  ShieldCheck,
  SquareKanban,
  ToggleRight,
  Workflow,
  X,
  type LucideIcon,
} from 'lucide-react'
import { Link, NavLink } from 'react-router'
import { useApprovals, useFacts, useHealth, useIntegrations, useLogout, useMe, useTasks } from '@/api/queries'
import { Logo } from '@/components/brand/Logo'
import { Count, Kbd } from '@/components/ui/Tag'
import { canWrite } from '@/lib/integrations'
import { cn } from '@/lib/utils'
import { AlertSound } from './AlertSound'
import { DesktopAlerts } from './DesktopAlerts'
import { waitsForOwner } from '@/lib/board'

type Item = { to: string; label: string; icon: LucideIcon; count?: number; tone?: 'accent' | 'neutral' }

function NavItem({ item, collapsed, onNavigate }: { item: Item; collapsed: boolean; onNavigate?: () => void }) {
  const Icon = item.icon
  return (
    <NavLink
      to={item.to}
      end={item.to === '/'}
      onClick={onNavigate}
      title={collapsed ? item.label : undefined}
      className={({ isActive }) =>
        cn(
          'flex h-10 items-center gap-3 rounded-xl text-[15px] font-medium no-underline transition-colors',
          collapsed ? 'justify-center' : 'px-3',
          isActive ? 'bg-[#1F1F1F] text-ink' : 'text-[#C4C4C4] hover:bg-[#191919] hover:text-ink',
        )
      }
    >
      <Icon aria-hidden className="size-[18px] shrink-0" strokeWidth={1.7} />
      {collapsed ? <span className="sr-only">{item.label}</span> : <span className="flex-1">{item.label}</span>}
      {!collapsed && item.count ? <Count value={item.count} tone={item.tone} /> : null}
    </NavLink>
  )
}

type Props = { collapsed: boolean; onToggle: () => void; onSearch: () => void; drawer?: boolean; onNavigate?: () => void }

export function Sidebar({ collapsed, onToggle, onSearch, drawer, onNavigate }: Props) {
  const me = useMe()
  const logout = useLogout()
  const tasks = useTasks()
  const facts = useFacts()
  const health = useHealth()
  const integrations = useIntegrations()
  const approvals = useApprovals()
  const review = tasks.data?.filter(waitsForOwner).length ?? 0
  const proposed = facts.data?.filter((f) => f.status === 'proposed').length ?? 0
  const asking = integrations.data?.integrations.filter((i) => i.pending).length ?? 0
  const waiting = approvals.data?.length ?? 0
  // Read-only until the answer says otherwise, so nothing changes under the owner when the feature is off.
  const sends = integrations.data?.enabled === true && integrations.data.integrations.some(canWrite)
  // Without the answer there is no telling what an integration may do.
  const unknown = integrations.isLoadingError

  const space: Item[] = [
    { to: '/', label: 'Overview', icon: LayoutGrid },
    { to: '/board', label: 'Board', icon: SquareKanban, count: review, tone: 'accent' },
    { to: '/memory', label: 'Memory', icon: BookMarked, count: proposed },
    { to: '/chat', label: 'Chat', icon: MessagesSquare },
    { to: '/modes', label: 'Modes', icon: ToggleRight },
  ]
  const config: Item[] = [
    { to: '/flow', label: 'Flow', icon: Workflow },
    { to: '/sources', label: 'Sources', icon: Cable },
    { to: '/agents', label: 'Agents', icon: Bot },
    { to: '/outputs', label: 'Outputs', icon: Send },
    { to: '/access', label: 'Access', icon: KeyRound },
    { to: '/integrations', label: 'Integrations', icon: Blocks, count: asking + waiting, tone: 'accent' },
    { to: '/health', label: 'Health', icon: HeartPulse, count: health.data?.errors ?? 0, tone: 'accent' },
  ]

  return (
    <nav aria-label="Principal" className={cn('flex min-h-svh shrink-0 flex-col bg-canvas pt-5 pb-3.5', collapsed ? 'w-[68px] px-2.5' : 'w-64 px-3.5')}>
      <div className={cn('flex items-center gap-2.5 pb-5', collapsed ? 'flex-col' : 'justify-between px-2')}>
        <span className="flex items-center gap-2.5">
          <Logo size={32} />
          {!collapsed && <span className="text-base font-semibold tracking-[-0.01em]">Fidus</span>}
        </span>
        <button
          type="button"
          aria-label={drawer ? 'Close the menu' : collapsed ? 'Expand the menu' : 'Collapse the menu'}
          aria-keyshortcuts="Control+B Meta+B"
          onClick={onToggle}
          className="flex size-8 items-center justify-center rounded-[10px] text-[#B8B8B8] hover:bg-[#1C1C1C] hover:text-ink"
        >
          {drawer ? <X aria-hidden className="size-[18px]" strokeWidth={1.8} /> : <PanelLeft aria-hidden className="size-[18px]" strokeWidth={1.8} />}
        </button>
      </div>

      <button
        type="button"
        onClick={onSearch}
        aria-label="Search"
        aria-keyshortcuts="Control+K Meta+K"
        className={cn(
          'mb-6 flex h-10 items-center gap-2.5 rounded-[14px] bg-card text-left text-sm text-[#B8B8B8] hover:bg-[#202020]',
          collapsed ? 'justify-center' : 'pr-2 pl-3',
        )}
      >
        <Search aria-hidden className="size-[17px] text-ink-2" strokeWidth={1.8} />
        {!collapsed && (
          <>
            <span className="flex-1">Search…</span>
            <Kbd>⌘</Kbd>
            <Kbd>K</Kbd>
          </>
        )}
      </button>

      {!collapsed && <p className="px-2.5 pb-2 text-[13px] text-[#8A8A8A]">Workspace</p>}
      <div className="flex flex-col gap-0.5">
        {space.map((i) => (
          <NavItem key={i.to} item={i} collapsed={collapsed} onNavigate={onNavigate} />
        ))}
      </div>
      {collapsed ? <div className="mx-2 my-3.5 h-px bg-[#242424]" /> : <p className="px-2.5 pt-6 pb-2 text-[13px] text-[#8A8A8A]">Settings</p>}
      <div className="flex flex-col gap-0.5">
        {config.map((i) => (
          <NavItem key={i.to} item={i} collapsed={collapsed} onNavigate={onNavigate} />
        ))}
      </div>

      <div className="flex-1" />
      {!collapsed && (
        <div className="mb-3 flex flex-col gap-2.5 rounded-2xl bg-[#1A1A1A] px-4 py-3.5">
          {!unknown && (
            <span className="flex items-center gap-2 text-[13px] text-muted">
              <ShieldCheck aria-hidden className="size-3.5" />
              {sends ? 'Sending allowed' : 'Read-only'}
            </span>
          )}
          <span className="text-[13px] leading-[18px] text-ink-2">
            {unknown
              ? "Fidus's agents never send from your accounts."
              : sends
                ? "Fidus's agents never send. Integrations you created can, within what you allowed."
                : 'Fidus reads your sources and suggests. It never sends from your accounts or deletes anything.'}
          </span>
          {sends && (
            <Link to="/integrations" onClick={onNavigate} className="text-[13px] text-ink underline underline-offset-2">
              See what they can do
            </Link>
          )}
        </div>
      )}
      <div className={cn('flex items-center gap-2.5 rounded-[14px] border border-[#242424] bg-[#1A1A1A] p-2', collapsed && 'flex-col')}>
        <span aria-hidden className="flex size-8 shrink-0 items-center justify-center rounded-[10px] bg-[#2A2A2A] text-[13px] font-semibold uppercase">
          {me.data?.username.slice(0, 1) ?? '·'}
        </span>
        {!collapsed && (
          <span className="flex min-w-0 flex-1 flex-col">
            <span className="truncate text-sm font-medium">{me.data?.username}</span>
            <span className="text-xs text-muted">Owner</span>
          </span>
        )}
        <AlertSound />
        <DesktopAlerts />
        <button
          type="button"
          aria-label="Sign out"
          disabled={logout.isPending}
          onClick={() => logout.mutate()}
          className="flex size-8 items-center justify-center rounded-[9px] bg-[#242424] text-ink-2 hover:text-ink"
        >
          <LogOut aria-hidden className="size-[15px]" />
        </button>
      </div>
    </nav>
  )
}
