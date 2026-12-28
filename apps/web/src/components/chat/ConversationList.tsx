import { ChevronRight, LoaderCircle } from 'lucide-react'
import type { ReactNode } from 'react'
import { NavLink } from 'react-router'
import type { Provider } from '@/api/client'
import type { Conversation } from '@/api/types/chat'
import { BrandIcon } from '@/components/brand/Brand'
import { useNow } from '@/hooks/useNow'
import { useStoredState } from '@/hooks/useStoredState'
import { agentBrand } from '@/lib/agents'
import { elapsed, timeAgo } from '@/lib/dates'
import { cn } from '@/lib/utils'

// ConversationList shows the conversations in three groups: the main list, those the agent is answering, and those
// the owner settled, which start folded.
export function ConversationList({ conversations, agents }: { conversations: Conversation[]; agents: Provider[] }) {
  const [openWorking, setOpenWorking] = useStoredState('fidus.chat.working', true)
  const [openSettled, setOpenSettled] = useStoredState('fidus.chat.settled', false)
  const working = conversations.filter((c) => c.working_since)
  const settled = conversations.filter((c) => !c.working_since && c.settled)
  const main = conversations.filter((c) => !c.working_since && !c.settled)
  const now = useNow(1000, working.length > 0)
  const item = (c: Conversation) => <Item key={c.id} conversation={c} agent={agents.find((a) => a.id === c.provider_id)} now={now} />
  return (
    <nav aria-label="Conversations" className="flex min-h-0 flex-1 flex-col gap-1 overflow-y-auto">
      {main.map(item)}
      {working.length > 0 && (
        <Group title="Working" count={working.length} open={openWorking} onToggle={() => setOpenWorking(!openWorking)}>
          {working.map(item)}
        </Group>
      )}
      {settled.length > 0 && (
        <Group title="Settled" count={settled.length} open={openSettled} onToggle={() => setOpenSettled(!openSettled)}>
          {settled.map(item)}
        </Group>
      )}
    </nav>
  )
}

function Group({ title, count, open, onToggle, children }: { title: string; count: number; open: boolean; onToggle: () => void; children: ReactNode }) {
  return (
    <div className="mt-2 flex flex-col gap-1 border-t border-line pt-2">
      <button
        type="button"
        aria-expanded={open}
        onClick={onToggle}
        className="flex items-center gap-2 rounded-lg px-3 py-1.5 text-[13px] text-muted hover:bg-hover hover:text-ink-2"
      >
        <span className="flex-1 text-left">{title}</span>
        <span className="text-[12px] text-faint">{count}</span>
        <ChevronRight aria-hidden className={cn('size-3.5 transition-transform', open && 'rotate-90')} />
      </button>
      {open && children}
    </div>
  )
}

function Item({ conversation: c, agent, now }: { conversation: Conversation; agent?: Provider; now: Date }) {
  return (
    <NavLink
      to={`/chat/${c.id}`}
      className={({ isActive }) =>
        cn(
          'flex items-center gap-2.5 rounded-xl px-3 py-2.5 text-[13.5px] hover:bg-hover',
          isActive ? 'bg-owner text-ink shadow-[inset_2px_0_0_var(--color-accent)]' : 'text-ink-2',
        )
      }
    >
      {agent && <BrandIcon brand={agentBrand(agent)} size={15} />}
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="truncate">{c.title || 'New conversation'}</span>
        <span className="flex items-center gap-1.5 text-[12px] text-muted">
          <span className="truncate">{agent?.name ?? 'Deleted agent'}</span>
          {c.working_since ? (
            <span className="ml-auto flex shrink-0 items-center gap-1 text-info">
              <LoaderCircle aria-hidden className="size-3 animate-spin" />
              Working {elapsed(c.working_since, now)}
            </span>
          ) : c.unread ? (
            <span className="ml-auto shrink-0 text-ok">Done</span>
          ) : (
            <span className="ml-auto shrink-0">{timeAgo(c.updated_at)}</span>
          )}
        </span>
      </span>
    </NavLink>
  )
}
