import { ArrowLeft, ArrowUp, Check, ChevronDown, MessageSquarePlus, MessagesSquare, Search, Trash2, X } from 'lucide-react'
import { useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { Link, NavLink, useNavigate, useParams } from 'react-router'
import { ApiError, type Provider, type Source } from '@/api/client'
import type { Action, Message } from '@/api/types/chat'
import {
  useConversation,
  useConversationContext,
  useConversations,
  useCreateConversation,
  useDeleteConversation,
  useProviders,
  useRenameConversation,
  useSendChat,
  useSettleChatAction,
} from '@/api/queries'
import { BrandIcon, BrandTile } from '@/components/brand/Brand'
import { CitedMessage } from '@/components/chat/CitedMessage'
import { CitedTask } from '@/components/chat/CitedTask'
import { MessageMarkdown, type Cite } from '@/components/tasks/MessageMarkdown'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { AreaTag } from '@/components/ui/Tag'
import { useToast } from '@/components/ui/toast-context'
import { agentBrand } from '@/lib/agents'
import { timeAgo } from '@/lib/dates'
import { cn } from '@/lib/utils'

const TOOLS: Record<string, string> = {
  create_task: 'New task',
  update_task: 'Edit task',
  move_task: 'Move task',
  delete_task: 'Delete task',
  accept_task: 'Accept proposal',
  discard_task: 'Discard proposal',
  accept_due: 'Use the new date',
  dismiss_due: 'Keep the date',
  add_fact: 'New fact',
}

const STATUS: Record<string, string> = { applied: 'Applied', dismissed: 'Dismissed', failed: 'Failed' }

function ActionCard({ conversation, action }: { conversation: number; action: Action }) {
  const settle = useSettleChatAction()
  const toast = useToast()
  const run = (apply: boolean) =>
    settle.mutate({ id: conversation, action: action.id, apply }, { onError: () => toast.show('Could not reach Fidus. Try again.', { tone: 'error' }) })
  return (
    <div role="group" aria-label={action.summary} className="flex flex-col gap-2 rounded-xl border border-line-2 bg-card px-3.5 py-3">
      <span className="text-[11.5px] font-medium tracking-wide text-muted uppercase">{TOOLS[action.tool] ?? action.tool}</span>
      <span className="text-[13.5px] leading-5 text-ink [overflow-wrap:anywhere]">{action.summary}</span>
      {action.status === 'pending' ? (
        <div className="flex items-center gap-2">
          <span className="mr-auto text-[12.5px] text-warn">Waiting for you</span>
          <Button size="sm" onClick={() => run(false)} disabled={settle.isPending}>
            <X aria-hidden className="size-3.5" /> Dismiss
          </Button>
          <Button size="sm" variant="primary" onClick={() => run(true)} disabled={settle.isPending}>
            <Check aria-hidden className="size-3.5" /> Apply
          </Button>
        </div>
      ) : (
        <span className={cn('text-[12.5px]', action.status === 'applied' ? 'text-ok' : action.status === 'failed' ? 'text-accent-ink' : 'text-muted')}>
          {STATUS[action.status] ?? action.status}
          {action.error && `: ${action.error}`}
        </span>
      )}
    </div>
  )
}

function Bubble({ conversation, message, agent }: { conversation: number; message: Message; agent?: Provider }) {
  if (message.role === 'tool') {
    return (
      <details className="group self-start text-[12.5px] text-muted">
        <summary className="inline-flex cursor-pointer list-none items-center gap-1.5 rounded-full border border-line-2 bg-surface px-2.5 py-1 select-none hover:text-ink-2 [&::-webkit-details-marker]:hidden">
          <Search aria-hidden className="size-3" />
          Looked up in Fidus
          <ChevronDown aria-hidden className="size-3 transition-transform group-open:rotate-180" />
        </summary>
        <pre className="mt-2 max-h-60 overflow-auto rounded-lg border border-line bg-well p-2.5 font-mono text-[12px] whitespace-pre-wrap [overflow-wrap:anywhere]">
          {message.text}
        </pre>
      </details>
    )
  }
  if (message.role === 'owner') {
    return (
      <p className="max-w-[80%] self-end rounded-[16px_16px_4px_16px] bg-owner px-3.5 py-2.5 text-[14px] leading-5 whitespace-pre-wrap text-ink [overflow-wrap:anywhere]">
        {message.text}
      </p>
    )
  }
  const anchor = (ref: string) => `cite-${message.id}-${ref}`
  const cites = new Map<string, Cite>([
    ...(message.cards ?? []).map((c, i): [string, Cite] => [c.ref, { anchor: anchor(c.ref), text: String(i + 1), label: `Message ${i + 1}` }]),
    ...(message.tasks ?? []).map((t): [string, Cite] => [t.ref, { anchor: anchor(t.ref), text: `#${t.id}`, label: `Task #${t.id}` }]),
  ])
  return (
    <div className="flex w-full max-w-[92%] flex-col gap-2 self-start">
      <span className="flex items-center gap-1.5 text-[12px] font-medium text-muted">
        {agent && <BrandIcon brand={agentBrand(agent)} size={13} />}
        {agent?.name ?? 'Agent'}
      </span>
      {message.text && (
        <div className="rounded-[4px_16px_16px_16px] border border-line-2 bg-card px-4 py-3 text-[14px] leading-[21px] text-ink-2 [overflow-wrap:anywhere]">
          <MessageMarkdown text={message.text} cites={cites} />
        </div>
      )}
      {message.tasks?.map((t) => (
        <CitedTask key={t.ref} id={anchor(t.ref)} card={t} />
      ))}
      {message.cards?.map((c, i) => (
        <CitedMessage key={c.ref} id={anchor(c.ref)} n={i + 1} card={c} />
      ))}
      {message.actions?.map((a) => (
        <ActionCard key={a.id} conversation={conversation} action={a} />
      ))}
    </div>
  )
}

const READS: Record<string, string> = { list_tasks: 'tasks', get_task: 'a task', list_facts: 'memory' }

function TypingDots({ name }: { name: string }) {
  return (
    <span
      role="status"
      aria-label={`${name} is writing`}
      className="flex items-center gap-1 rounded-[4px_16px_16px_16px] border border-line-2 bg-card px-3.5 py-3"
    >
      {['', '[animation-delay:150ms]', '[animation-delay:300ms]'].map((delay) => (
        <span key={delay} data-dot className={cn('size-1.5 animate-[dot_1.2s_ease-in-out_infinite] rounded-full bg-ink-3', delay)} />
      ))}
    </span>
  )
}

const DOT: Record<string, string> = { connected: 'bg-ok', error: 'bg-accent', disconnected: 'bg-faint' }

function PanelSection({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-2">
      <h3 className="text-[11.5px] font-medium tracking-wide text-muted uppercase">{title}</h3>
      {children}
    </section>
  )
}

function Stat({ to, children }: { to?: string; children: ReactNode }) {
  const body = <span className="flex items-center justify-between gap-2 text-[13px] text-ink-2">{children}</span>
  return to ? (
    <Link to={to} className="rounded-lg px-2 py-1 -mx-2 hover:bg-hover">
      {body}
    </Link>
  ) : (
    <span className="px-0 py-1">{body}</span>
  )
}

// ContextPanel shows what the agent of a conversation works with: its sources, areas, modes and lane.
function ContextPanel({ id }: { id: number }) {
  const context = useConversationContext(id)
  const c = context.data
  return (
    <aside aria-label="About this conversation" className="hidden w-80 shrink-0 flex-col gap-6 overflow-y-auto border-l border-line bg-surface p-5 xl:flex">
      {c && (
        <>
          <PanelSection title="Agent">
            <span className="flex items-center gap-3">
              <BrandTile brand={c.agent.kind === 'claude_code' ? 'claude' : 'generic'} size={36} />
              <span className="flex min-w-0 flex-col">
                <span className="truncate text-sm font-medium">{c.agent.name}</span>
                <span className="truncate text-[12.5px] text-muted">{c.agent.model}</span>
              </span>
            </span>
            <span className="flex flex-wrap gap-1.5 text-[12px]">
              <span className="rounded-full bg-hover px-2 py-0.5 text-ink-3">{c.agent.custom_prompt ? 'Custom prompt' : 'Default prompt'}</span>
              {c.agent.has_instructions && <span className="rounded-full bg-hover px-2 py-0.5 text-ink-3">Own instructions</span>}
            </span>
            <Link to="/agents" className="text-[12.5px] text-muted underline underline-offset-2 hover:text-ink">
              Edit the agent
            </Link>
          </PanelSection>
          <PanelSection title="Sources it reads">
            {c.sources.length === 0 && <p className="text-[13px] text-muted">None yet.</p>}
            {c.sources.map((s) => (
              <span key={s.id} className="flex items-center gap-2.5 text-[13px]">
                <BrandIcon brand={s.kind as Source['kind']} size={15} />
                <span className="flex-1 truncate">{s.name}</span>
                {!s.enabled && <span className="text-[12px] text-muted">off</span>}
                <span aria-label={s.status} className={cn('size-2 rounded-full', DOT[s.status] ?? 'bg-faint')} />
              </span>
            ))}
          </PanelSection>
          <PanelSection title="Areas">
            {c.areas.length === 0 ? (
              <p className="text-[13px] leading-[18px] text-muted">None: it sees what its sources bring and items with no area.</p>
            ) : (
              <span className="flex flex-wrap gap-1.5">
                {c.areas.map((a) => (
                  <AreaTag key={a} area={a} />
                ))}
              </span>
            )}
          </PanelSection>
          {c.modes.length > 0 && (
            <PanelSection title="Modes on">
              {c.modes.map((m) => (
                <p key={m} className="text-[13px] leading-[18px] text-ink-2">
                  {m}
                </p>
              ))}
            </PanelSection>
          )}
          <PanelSection title="In its lane">
            <Stat to="/board">{c.lane.open} open tasks</Stat>
            {c.lane.review > 0 && <Stat to="/board">{c.lane.review} to review</Stat>}
            {c.lane.likely_done > 0 && <Stat to="/board">{c.lane.likely_done} probably done</Stat>}
            {c.lane.proposed_dates > 0 && <Stat to="/board">{c.lane.proposed_dates} new dates proposed</Stat>}
            {c.lane.messages > 0 && <Stat>{c.lane.messages} messages it can search</Stat>}
            <Stat to="/memory">
              {c.lane.facts} facts{c.lane.proposed_facts > 0 && `, ${c.lane.proposed_facts} to confirm`}
            </Stat>
          </PanelSection>
          <PanelSection title="This conversation">
            <Stat>{c.talk.messages} messages</Stat>
            {c.talk.pending > 0 && <Stat>{c.talk.pending} waiting for you</Stat>}
            {c.talk.applied > 0 && <Stat>{c.talk.applied} applied</Stat>}
            {c.talk.dismissed > 0 && <Stat>{c.talk.dismissed} dismissed</Stat>}
          </PanelSection>
          <p className="text-[12.5px] leading-[18px] text-muted">It only sees this lane, and nothing changes until you press Apply.</p>
        </>
      )}
    </aside>
  )
}

function Conversation({ id, agents }: { id: number; agents: Provider[] }) {
  const detail = useConversation(id)
  const send = useSendChat()
  const rename = useRenameConversation()
  const remove = useDeleteConversation()
  const navigate = useNavigate()
  const toast = useToast()
  const [text, setText] = useState('')
  const [pending, setPending] = useState('')
  const [draft, setDraft] = useState('')
  const [reading, setReading] = useState<string[]>([])
  const [error, setError] = useState('')
  const [title, setTitle] = useState<string | null>(null)
  const [deleting, setDeleting] = useState(false)
  const end = useRef<HTMLDivElement>(null)
  const conv = detail.data?.conversation
  const agent = agents.find((a) => a.id === conv?.provider_id)
  const messages = detail.data?.messages ?? []
  const name = agent?.name ?? 'the agent'

  useEffect(() => end.current?.scrollIntoView?.({ block: 'end' }), [messages.length, pending, draft])

  function submit() {
    const value = text.trim()
    if (!value || send.isPending) return
    setError('')
    setPending(value)
    setText('')
    send.mutate(
      {
        id,
        text: value,
        onEvent: (e) => {
          if (e.type === 'message') {
            if (e.message.role === 'owner') setPending('')
            if (e.message.role === 'agent') setDraft('')
          } else if (e.type === 'delta') {
            setReading([])
            setDraft((d) => d + e.text)
          } else if (e.type === 'reset') setDraft('')
          else if (e.type === 'reading') setReading(e.tools)
        },
      },
      {
        onError: (err) => {
          setText(value)
          setError(err instanceof ApiError ? err.message : 'Could not reach Fidus. Try again.')
        },
        onSettled: () => {
          setPending('')
          setDraft('')
          setReading([])
        },
      },
    )
  }

  function onKey(e: KeyboardEvent<HTMLTextAreaElement>) {
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault()
      submit()
    }
  }

  function saveTitle() {
    if (title === null || !conv || title.trim() === conv.title) return setTitle(null)
    rename.mutate({ id, title: title.trim() }, { onSettled: () => setTitle(null) })
  }

  return (
    <>
      <section className="flex min-w-0 flex-1 flex-col">
        <header className="flex items-center gap-3 border-b border-line px-4 py-3 md:px-6">
          <Link to="/chat" aria-label="All conversations" className="text-muted hover:text-ink md:hidden">
            <ArrowLeft className="size-5" />
          </Link>
          {agent && <BrandTile brand={agentBrand(agent)} size={34} />}
          <span className="flex min-w-0 flex-1 flex-col">
            {conv && (
              <input
                aria-label="Conversation title"
                value={title ?? conv?.title ?? ''}
                placeholder="New conversation"
                maxLength={120}
                onChange={(e) => setTitle(e.target.value)}
                onBlur={saveTitle}
                onKeyDown={(e) => e.key === 'Enter' && (e.currentTarget.blur(), saveTitle())}
                className="w-full truncate bg-transparent text-[15px] font-semibold outline-none placeholder:text-faint"
              />
            )}
            <span className="text-[12.5px] text-muted">{name}</span>
          </span>
          <Button size="icon-sm" variant="ghost" aria-label="Delete conversation" onClick={() => setDeleting(true)}>
            <Trash2 aria-hidden className="size-4" />
          </Button>
        </header>
        <div className="flex flex-1 flex-col gap-5 overflow-y-auto px-4 py-6 md:px-8">
          {messages.length === 0 && !pending && (
            <p className="m-auto max-w-sm text-center text-[13.5px] leading-5 text-muted">
              Ask {name} about its tasks and memory. It only sees its own lane, and nothing changes until you press Apply.
            </p>
          )}
          {messages.map((m) => (
            <Bubble key={m.id} conversation={id} message={m} agent={agent} />
          ))}
          {pending && (
            <p className="max-w-[80%] self-end rounded-[16px_16px_4px_16px] bg-owner px-3.5 py-2.5 text-[14px] leading-5 whitespace-pre-wrap text-ink opacity-70">
              {pending}
            </p>
          )}
          {send.isPending &&
            (draft ? (
              <div className="max-w-[92%] self-start rounded-[4px_16px_16px_16px] border border-line-2 bg-card px-4 py-3 text-[14px] leading-[21px] text-ink-2 [overflow-wrap:anywhere]">
                <MessageMarkdown text={draft} />
              </div>
            ) : (
              <span className="flex items-center gap-2.5 self-start">
                <TypingDots name={name} />
                {reading.length > 0 && <span className="text-[12.5px] text-muted">Looking up {reading.map((t) => READS[t] ?? t).join(', ')}…</span>}
              </span>
            ))}
          <div ref={end} />
        </div>
        <div className="border-t border-line px-4 py-3 md:px-6">
          {error && (
            <p role="alert" className="mb-2 rounded-xl bg-danger-soft px-3.5 py-2 text-[13px] text-accent-ink">
              {error}
            </p>
          )}
          <div className="flex items-end gap-2 rounded-2xl border border-line-2 bg-card p-2 focus-within:border-ink-3">
            <textarea
              aria-label={`Message ${name}`}
              rows={1}
              maxLength={8000}
              value={text}
              onChange={(e) => setText(e.target.value)}
              onKeyDown={onKey}
              placeholder={`Message ${name}`}
              className="field-sizing-content max-h-48 min-h-9 flex-1 resize-none bg-transparent px-2 py-1.5 text-[14px] leading-5 outline-none placeholder:text-faint"
            />
            <Button size="icon" variant="primary" aria-label="Send" disabled={!text.trim() || send.isPending} onClick={submit}>
              <ArrowUp aria-hidden className="size-4" />
            </Button>
          </div>
        </div>
        {deleting && (
          <Dialog
            open
            onClose={() => setDeleting(false)}
            title="Delete this conversation?"
            footer={
              <>
                <Button onClick={() => setDeleting(false)}>Cancel</Button>
                <Button
                  variant="accent"
                  onClick={() =>
                    remove.mutate(id, {
                      onSuccess: () => navigate('/chat'),
                      onError: () => toast.show('Could not delete the conversation.', { tone: 'error' }),
                      onSettled: () => setDeleting(false),
                    })
                  }
                >
                  Delete
                </Button>
              </>
            }
          >
            <p className="text-[13.5px] leading-5 text-ink-3">Its messages are deleted. Tasks and facts you applied from it stay.</p>
          </Dialog>
        )}
      </section>
      <ContextPanel id={id} />
    </>
  )
}

export default function ChatPage() {
  const params = useParams()
  const id = params.id ? Number(params.id) : null
  const providers = useProviders()
  const conversations = useConversations()
  const create = useCreateConversation()
  const navigate = useNavigate()
  const toast = useToast()
  const agents = providers.data ?? []
  const agentOf = (providerID?: number) => agents.find((a) => a.id === providerID)

  const start = (agent: Provider) =>
    create.mutate(agent.id, {
      onSuccess: (c) => navigate(`/chat/${c.id}`),
      onError: () => toast.show('Could not start the conversation.', { tone: 'error' }),
    })

  return (
    <div className="flex h-[calc(100svh-3.5rem)] md:h-svh">
      <aside className={cn('w-full shrink-0 flex-col gap-4 border-r border-line bg-surface p-4 md:flex md:w-72', id ? 'hidden' : 'flex')}>
        <h1 className="text-[22px] leading-7 font-semibold tracking-[-0.02em]">Chat</h1>
        <div className="flex flex-col gap-1.5">
          {agents.map((a) => (
            <button
              key={a.id}
              type="button"
              aria-label={`New chat with ${a.name}`}
              disabled={create.isPending}
              onClick={() => start(a)}
              className="flex items-center gap-2.5 rounded-xl border border-dashed border-line-2 px-3 py-2 text-left text-[13.5px] text-ink-2 hover:border-ink-3 hover:text-ink"
            >
              <MessageSquarePlus aria-hidden className="size-4 text-muted" />
              <span className="flex-1 truncate">New chat with {a.name}</span>
              <BrandIcon brand={agentBrand(a)} size={15} />
            </button>
          ))}
        </div>
        <nav aria-label="Conversations" className="flex min-h-0 flex-1 flex-col gap-1 overflow-y-auto">
          {conversations.data?.map((c) => {
            const a = agentOf(c.provider_id)
            return (
              <NavLink
                key={c.id}
                to={`/chat/${c.id}`}
                className={({ isActive }) =>
                  cn(
                    'flex items-center gap-2.5 rounded-xl px-3 py-2.5 text-[13.5px] hover:bg-hover',
                    isActive ? 'bg-raised text-ink shadow-[inset_2px_0_0_var(--color-accent)]' : 'text-ink-2',
                  )
                }
              >
                {a && <BrandIcon brand={agentBrand(a)} size={15} />}
                <span className="flex min-w-0 flex-1 flex-col">
                  <span className="truncate">{c.title || 'New conversation'}</span>
                  <span className="text-[12px] text-muted">
                    {a?.name ?? 'Deleted agent'} · {timeAgo(c.updated_at)}
                  </span>
                </span>
              </NavLink>
            )
          })}
        </nav>
      </aside>
      {id ? (
        <Conversation key={id} id={id} agents={agents} />
      ) : (
        <section aria-label="Start a conversation" className="hidden flex-1 flex-col items-center justify-center gap-6 p-8 md:flex">
          <span className="flex size-12 items-center justify-center rounded-2xl bg-card text-ink-2">
            <MessagesSquare aria-hidden className="size-6" />
          </span>
          <span className="flex max-w-md flex-col gap-1.5 text-center">
            <h2 className="text-xl font-semibold tracking-[-0.02em]">Talk to an agent</h2>
            <p className="text-[13.5px] leading-5 text-muted">Each one only sees its own sources and areas, and you confirm every change it proposes.</p>
          </span>
          <div className="grid w-full max-w-xl gap-2.5 sm:grid-cols-2">
            {agents.map((a) => (
              <button
                key={a.id}
                type="button"
                disabled={create.isPending}
                onClick={() => start(a)}
                className="flex items-center gap-3 rounded-2xl border border-line-2 bg-card px-4 py-3.5 text-left hover:border-ink-3"
              >
                <BrandTile brand={agentBrand(a)} size={36} />
                <span className="flex min-w-0 flex-col">
                  <span className="truncate text-sm font-medium">{a.name}</span>
                  <span className="truncate text-[12.5px] text-muted">{a.model}</span>
                </span>
              </button>
            ))}
          </div>
        </section>
      )}
    </div>
  )
}
