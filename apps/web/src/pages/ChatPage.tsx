import {
  ArrowLeft,
  ArrowUp,
  Brain,
  CalendarClock,
  Check,
  ChevronRight,
  CircleCheck,
  Clock,
  ImagePlus,
  Inbox,
  Archive,
  ArchiveRestore,
  ListTodo,
  MessageSquare,
  MessageSquarePlus,
  MessagesSquare,
  PanelRight,
  Search,
  Settings2,
  ShieldCheck,
  ToggleRight,
  Trash2,
  X,
  type LucideIcon,
} from 'lucide-react'
import { useEffect, useRef, useState, type ClipboardEvent, type DragEvent, type KeyboardEvent, type ReactNode } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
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
  useSeenConversation,
  useSendChat,
  useSettleConversation,
  useSettleChatAction,
} from '@/api/queries'
import { BrandIcon, BrandTile } from '@/components/brand/Brand'
import { CitedMessage } from '@/components/chat/CitedMessage'
import { CitedTask } from '@/components/chat/CitedTask'
import { ConversationList } from '@/components/chat/ConversationList'
import { ComposerPictures, MessagePictures } from '@/components/chat/Pictures'
import { MessageMarkdown, type Cite } from '@/components/tasks/MessageMarkdown'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { AreaTag } from '@/components/ui/Tag'
import { useToast } from '@/components/ui/toast-context'
import { useStoredState } from '@/hooks/useStoredState'
import { agentBrand } from '@/lib/agents'
import { MAX_PICTURES, PictureError, readPicture, type Picture } from '@/lib/pictures'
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

const OWNER =
  'max-w-[80%] self-end rounded-2xl border border-line-2 bg-card px-4 py-2.5 text-[14px] leading-[22px] whitespace-pre-wrap text-ink [overflow-wrap:anywhere]'
const REPLY = 'text-[14px] leading-6 text-ink-2 [overflow-wrap:anywhere]'

function Bubble({ conversation, message, agent }: { conversation: number; message: Message; agent?: Provider }) {
  if (message.role === 'tool') {
    return (
      <details className="group w-full border-b border-line pb-2.5 text-[13px] text-muted">
        <summary className="inline-flex cursor-pointer list-none items-center gap-1.5 select-none hover:text-ink-2 [&::-webkit-details-marker]:hidden">
          Looked up in Fidus
          <ChevronRight aria-hidden className="size-3.5 transition-transform group-open:rotate-90" />
        </summary>
        <pre className="mt-2 max-h-60 overflow-auto rounded-lg border border-line bg-well p-2.5 font-mono text-[12px] whitespace-pre-wrap [overflow-wrap:anywhere]">
          {message.text}
        </pre>
      </details>
    )
  }
  if (message.role === 'owner') {
    return (
      <>
        {message.images && message.images.length > 0 && <MessagePictures conversation={conversation} images={message.images} />}
        {message.text && <p className={OWNER}>{message.text}</p>}
      </>
    )
  }
  const anchor = (ref: string) => `cite-${message.id}-${ref}`
  const cites = new Map<string, Cite>([
    ...(message.cards ?? []).map((c, i): [string, Cite] => [c.ref, { anchor: anchor(c.ref), text: String(i + 1), label: `Message ${i + 1}` }]),
    ...(message.tasks ?? []).map((t): [string, Cite] => [t.ref, { anchor: anchor(t.ref), text: `#${t.id}`, label: `Task #${t.id}` }]),
  ])
  return (
    <div aria-label={agent?.name ?? 'Agent'} className="flex w-full flex-col gap-2.5">
      {message.text && (
        <div className={REPLY}>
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
    <span role="status" aria-label={`${name} is writing`} className="flex items-center gap-1 py-2">
      {['', '[animation-delay:150ms]', '[animation-delay:300ms]'].map((delay) => (
        <span key={delay} data-dot className={cn('size-1.5 animate-[dot_1.2s_ease-in-out_infinite] rounded-full bg-ink-3', delay)} />
      ))}
    </span>
  )
}

const DOT: Record<string, string> = { connected: 'bg-ok', error: 'bg-accent', disconnected: 'bg-faint' }

function PanelSection({ title, children }: { title?: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-0.5 px-4 py-3.5">
      {title && <h3 className="mb-1.5 text-[12.5px] text-muted">{title}</h3>}
      {children}
    </section>
  )
}

function Row({ icon: Icon, to, children }: { icon: LucideIcon; to?: string; children: ReactNode }) {
  const body = (
    <>
      <Icon aria-hidden className="size-4 shrink-0 text-muted" strokeWidth={1.8} />
      <span className="min-w-0 flex-1 truncate">{children}</span>
      {to && <ChevronRight aria-hidden className="size-3.5 shrink-0 text-faint group-hover:text-ink-3" />}
    </>
  )
  const row = 'group -mx-2 flex items-center gap-3 rounded-lg px-2 py-1.5 text-[13.5px] text-ink-2'
  return to ? (
    <Link to={to} className={cn(row, 'hover:bg-hover hover:text-ink')}>
      {body}
    </Link>
  ) : (
    <span className={row}>{body}</span>
  )
}

// ContextPanel shows what the agent of a conversation works with: its sources, areas, modes and lane.
function ContextPanel({ id }: { id: number }) {
  const context = useConversationContext(id)
  const c = context.data
  return (
    <aside
      aria-label="About this conversation"
      className="absolute top-14 right-4 z-10 hidden max-h-[calc(100%-4.5rem)] w-[328px] overflow-y-auto rounded-2xl xl:block"
    >
      {c && (
        <div className="flex flex-col divide-y divide-line-2 rounded-2xl border border-line-2 bg-card shadow-[0_20px_50px_rgba(0,0,0,0.45)]">
          <PanelSection>
            <span className="flex items-center gap-3">
              <BrandTile brand={c.agent.kind === 'claude_code' ? 'claude' : 'generic'} size={34} />
              <span className="flex min-w-0 flex-1 flex-col">
                <span className="truncate text-[14px] font-semibold text-ink">{c.agent.name}</span>
                <span className="truncate font-mono text-[11.5px] text-muted">{c.agent.model}</span>
              </span>
              <Link
                to="/agents"
                aria-label="Edit the agent"
                className="flex size-8 items-center justify-center rounded-lg text-muted hover:bg-hover hover:text-ink"
              >
                <Settings2 aria-hidden className="size-4" strokeWidth={1.8} />
              </Link>
            </span>
            <span className="mt-2.5 flex flex-wrap gap-1.5 text-[12px]">
              <span className="rounded-md border border-line-2 bg-surface px-2 py-0.5 text-ink-3">
                {c.agent.custom_prompt ? 'Custom prompt' : 'Default prompt'}
              </span>
              {c.agent.has_instructions && <span className="rounded-md border border-line-2 bg-surface px-2 py-0.5 text-ink-3">Own instructions</span>}
            </span>
          </PanelSection>
          <PanelSection title="Sources it reads">
            {c.sources.length === 0 && <p className="py-1 text-[13px] text-muted">None yet.</p>}
            {c.sources.map((s) => (
              <span key={s.id} className="-mx-2 flex items-center gap-3 rounded-lg px-2 py-1.5 text-[13.5px] text-ink-2">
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
              <span className="flex flex-wrap gap-1.5 pt-0.5">
                {c.areas.map((a) => (
                  <AreaTag key={a} area={a} />
                ))}
              </span>
            )}
          </PanelSection>
          {c.modes.length > 0 && (
            <PanelSection title="Modes on">
              {c.modes.map((m) => (
                <Row key={m} icon={ToggleRight}>
                  {m}
                </Row>
              ))}
            </PanelSection>
          )}
          <PanelSection title="In its lane">
            <Row icon={ListTodo} to="/board">
              {c.lane.open} open tasks
            </Row>
            {c.lane.review > 0 && (
              <Row icon={Inbox} to="/board">
                {c.lane.review} to review
              </Row>
            )}
            {c.lane.likely_done > 0 && (
              <Row icon={CircleCheck} to="/board">
                {c.lane.likely_done} probably done
              </Row>
            )}
            {c.lane.proposed_dates > 0 && (
              <Row icon={CalendarClock} to="/board">
                {c.lane.proposed_dates} new dates proposed
              </Row>
            )}
            {c.lane.messages > 0 && <Row icon={Search}>{c.lane.messages} messages it can search</Row>}
            <Row icon={Brain} to="/memory">
              {c.lane.facts} facts{c.lane.proposed_facts > 0 && `, ${c.lane.proposed_facts} to confirm`}
            </Row>
          </PanelSection>
          <PanelSection title="This conversation">
            <Row icon={MessageSquare}>{c.talk.messages} messages</Row>
            {c.talk.pending > 0 && <Row icon={Clock}>{c.talk.pending} waiting for you</Row>}
            {c.talk.applied > 0 && <Row icon={Check}>{c.talk.applied} applied</Row>}
            {c.talk.dismissed > 0 && <Row icon={X}>{c.talk.dismissed} dismissed</Row>}
          </PanelSection>
          <p className="flex items-start gap-2 px-4 py-3.5 text-[12px] leading-[17px] text-muted">
            <ShieldCheck aria-hidden className="mt-px size-3.5 shrink-0" />
            It only sees this lane, and nothing changes until you press Apply.
          </p>
        </div>
      )}
    </aside>
  )
}

function Conversation({ id, agents }: { id: number; agents: Provider[] }) {
  const send = useSendChat()
  const detail = useConversation(id, !send.isPending)
  const settle = useSettleConversation()
  const seen = useSeenConversation()
  const rename = useRenameConversation()
  const remove = useDeleteConversation()
  const navigate = useNavigate()
  const toast = useToast()
  const [text, setText] = useState('')
  const [pictures, setPictures] = useState<Picture[]>([])
  const [pending, setPending] = useState('')
  const [draft, setDraft] = useState('')
  const [reading, setReading] = useState<string[]>([])
  const [error, setError] = useState('')
  const [title, setTitle] = useState<string | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [panel, setPanel] = useStoredState('fidus.chat.panel', true)
  const end = useRef<HTMLDivElement>(null)
  const conv = detail.data?.conversation
  const agent = agents.find((a) => a.id === conv?.provider_id)
  const messages = detail.data?.messages ?? []
  const name = agent?.name ?? 'the agent'
  // The agent may still be answering a turn sent before this page opened: the server says so until it ends.
  const answering = send.isPending || !!conv?.working_since
  const unread = conv?.unread && !answering

  const markSeen = seen.mutate
  useEffect(() => {
    if (unread) markSeen(id)
  }, [unread, id, markSeen])

  useEffect(() => end.current?.scrollIntoView?.({ block: 'end' }), [messages.length, pending, draft])

  async function attach(files: Iterable<File>) {
    const list = [...files]
    if (list.length === 0) return
    const room = MAX_PICTURES - pictures.length
    if (list.length > room) toast.show(`Attach up to ${MAX_PICTURES} pictures.`, { tone: 'error' })
    const read: Picture[] = []
    for (const file of list.slice(0, Math.max(0, room))) {
      try {
        read.push(await readPicture(file))
      } catch (err) {
        toast.show(err instanceof PictureError ? err.message : 'Could not read that picture.', { tone: 'error' })
      }
    }
    if (read.length) setPictures((p) => [...p, ...read].slice(0, MAX_PICTURES))
  }

  function onPaste(e: ClipboardEvent<HTMLTextAreaElement>) {
    const files = [...e.clipboardData.files]
    if (files.length === 0) return
    e.preventDefault()
    void attach(files)
  }

  function onDrop(e: DragEvent<HTMLDivElement>) {
    if (e.dataTransfer.files.length === 0) return
    e.preventDefault()
    void attach(e.dataTransfer.files)
  }

  function submit() {
    const value = text.trim()
    if ((!value && pictures.length === 0) || answering) return
    const sending = pictures
    setError('')
    setPending(value)
    setText('')
    setPictures([])
    send.mutate(
      {
        id,
        text: value,
        images: sending.map((p) => p.data),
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
        onSuccess: () => markSeen(id),
        onError: (err) => {
          setText(value)
          setPictures(sending)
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
      <section className="relative flex min-w-0 flex-1 flex-col bg-canvas">
        <header className="flex h-12 items-center gap-2.5 px-4 md:px-5">
          <Link to="/chat" aria-label="All conversations" className="text-muted hover:text-ink md:hidden">
            <ArrowLeft className="size-5" />
          </Link>
          {agent && <BrandIcon brand={agentBrand(agent)} size={15} />}
          <span className="shrink-0 text-[13.5px] text-muted">{name}</span>
          <span aria-hidden className="text-faint">
            /
          </span>
          {conv && (
            <input
              aria-label="Conversation title"
              value={title ?? conv?.title ?? ''}
              placeholder="New conversation"
              maxLength={120}
              onChange={(e) => setTitle(e.target.value)}
              onBlur={saveTitle}
              onKeyDown={(e) => e.key === 'Enter' && (e.currentTarget.blur(), saveTitle())}
              className="min-w-0 flex-1 truncate bg-transparent text-[13.5px] font-medium text-ink outline-none placeholder:text-faint"
            />
          )}
          <Button
            size="icon-sm"
            variant="ghost"
            aria-label="Show what the agent works with"
            aria-pressed={panel}
            onClick={() => setPanel(!panel)}
            className={cn('hidden xl:flex', panel && 'bg-hover text-ink')}
          >
            <PanelRight aria-hidden className="size-4" />
          </Button>
          {conv && (
            <Button
              size="icon-sm"
              variant="ghost"
              aria-label={conv.settled ? 'Bring back' : 'Settle'}
              title={conv.settled ? 'Bring back to the main list' : 'Settle: move to Settled'}
              disabled={settle.isPending}
              onClick={() => settle.mutate({ id, settled: !conv.settled })}
            >
              {conv.settled ? <ArchiveRestore aria-hidden className="size-4" /> : <Archive aria-hidden className="size-4" />}
            </Button>
          )}
          <Button size="icon-sm" variant="ghost" aria-label="Delete conversation" onClick={() => setDeleting(true)}>
            <Trash2 aria-hidden className="size-4" />
          </Button>
        </header>
        {panel && <ContextPanel id={id} />}
        <div className="flex-1 overflow-y-auto">
          <div className={cn('flex min-h-full flex-col px-4 md:px-8', panel && 'xl:pr-[360px]')}>
            <div className="mx-auto flex w-full max-w-[760px] flex-1 flex-col gap-6 py-6">
              {messages.length === 0 && !pending && (
                <p className="m-auto max-w-sm text-center text-[13.5px] leading-5 text-muted">
                  Ask {name} about its tasks and memory. It only sees its own lane, and nothing changes until you press Apply.
                </p>
              )}
              {messages.map((m) => (
                <Bubble key={m.id} conversation={id} message={m} agent={agent} />
              ))}
              {pending && <p className={cn(OWNER, 'opacity-70')}>{pending}</p>}
              {answering &&
                (draft ? (
                  <div className={REPLY}>
                    <MessageMarkdown text={draft} />
                  </div>
                ) : (
                  <span className="flex items-center gap-2.5">
                    <TypingDots name={name} />
                    {reading.length > 0 && <span className="text-[13px] text-muted">Looking up {reading.map((t) => READS[t] ?? t).join(', ')}…</span>}
                  </span>
                ))}
              <div ref={end} />
            </div>
          </div>
        </div>
        <div className={cn('px-4 pb-4 md:px-8', panel && 'xl:pr-[360px]')}>
          <div className="mx-auto w-full max-w-[760px]">
            {error && (
              <p role="alert" className="mb-2 rounded-xl bg-danger-soft px-3.5 py-2 text-[13px] text-accent-ink">
                {error}
              </p>
            )}
            <div
              onDragOver={(e) => e.dataTransfer.types.includes('Files') && e.preventDefault()}
              onDrop={onDrop}
              className="flex flex-col rounded-[20px] border border-line-2 bg-card shadow-[0_12px_40px_rgba(0,0,0,0.35)] focus-within:border-ink-3/60"
            >
              <ComposerPictures pictures={pictures} onRemove={(i) => setPictures((p) => p.filter((_, j) => j !== i))} />
              <textarea
                aria-label={`Message ${name}`}
                rows={1}
                maxLength={8000}
                value={text}
                onChange={(e) => setText(e.target.value)}
                onKeyDown={onKey}
                onPaste={onPaste}
                placeholder={`Message ${name}`}
                className="field-sizing-content max-h-48 min-h-12 resize-none bg-transparent px-4 pt-3.5 pb-1 text-[14px] leading-[22px] outline-none placeholder:text-faint"
              />
              <div className="flex items-center gap-2 px-3 pb-3">
                <label
                  title="Attach pictures"
                  className="flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-full text-muted hover:bg-hover hover:text-ink has-focus-visible:outline-2 has-focus-visible:outline-ink"
                >
                  <ImagePlus aria-hidden className="size-4" />
                  <input
                    type="file"
                    aria-label="Attach pictures"
                    accept="image/png,image/jpeg,image/gif,image/webp"
                    multiple
                    className="sr-only"
                    onChange={(e) => {
                      void attach(e.target.files ?? [])
                      e.target.value = ''
                    }}
                  />
                </label>
                {agent && (
                  <span className="flex min-w-0 items-center gap-1.5 rounded-lg px-1.5 py-1 text-[12.5px] text-muted">
                    <BrandIcon brand={agentBrand(agent)} size={13} />
                    <span className="truncate text-ink-3">{agent.name}</span>
                    <span className="truncate font-mono text-[11.5px]">{agent.model}</span>
                  </span>
                )}
                <button
                  type="button"
                  aria-label="Send"
                  disabled={(!text.trim() && pictures.length === 0) || answering}
                  onClick={submit}
                  className="ml-auto flex size-8 shrink-0 items-center justify-center rounded-full bg-ink text-canvas hover:bg-white disabled:bg-hover disabled:text-faint"
                >
                  <ArrowUp aria-hidden className="size-4" strokeWidth={2.2} />
                </button>
              </div>
            </div>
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

  const start = (agent: Provider) =>
    create.mutate(agent.id, {
      onSuccess: (c) => navigate(`/chat/${c.id}`),
      onError: () => toast.show('Could not start the conversation.', { tone: 'error' }),
    })

  return (
    <div className="flex h-[calc(100svh-3.5rem)] overflow-hidden md:h-svh md:rounded-l-[20px]">
      <aside className={cn('w-full shrink-0 flex-col gap-4 border-r border-line-2 bg-card p-4 md:flex md:w-72', id ? 'hidden' : 'flex')}>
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
        <ConversationList conversations={conversations.data ?? []} agents={agents} />
      </aside>
      {id ? (
        <Conversation key={id} id={id} agents={agents} />
      ) : (
        <section aria-label="Start a conversation" className="hidden flex-1 flex-col items-center justify-center gap-6 bg-canvas p-8 md:flex">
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
