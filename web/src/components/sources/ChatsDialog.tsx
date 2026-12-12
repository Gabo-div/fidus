import { Check, Megaphone, Search, Users } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import type { Source } from '@/api/client'
import { useSetSourceFilter, useSourceChats } from '@/api/queries'
import { BrandTile } from '@/components/brand/Brand'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Empty, Skeleton } from '@/components/ui/Empty'
import { Segmented } from '@/components/ui/Segmented'
import { useToast } from '@/components/ui/Toast'
import { timeAgo } from '@/lib/dates'
import { cn } from '@/lib/utils'

const CHAT_KIND: Record<string, string> = { person: 'Person', group: 'Group', channel: 'Channel' }

type Mode = Source['filter_mode']
const MODES: { value: Mode; title: string; hint: string }[] = [
  { value: 'all', title: 'All', hint: 'Every chat, new ones included.' },
  { value: 'allow', title: 'Only these', hint: 'Allow list: everything else is ignored.' },
  { value: 'block', title: 'All but these', hint: 'Block list: reads everything except these.' },
]

export function ChatsDialog({ source, onClose }: { source: Source; onClose: () => void }) {
  const chats = useSourceChats(source.id)
  const save = useSetSourceFilter()
  const toast = useToast()
  const [mode, setMode] = useState<Mode>(source.filter_mode)
  const [picked, setPicked] = useState<Set<string>>(new Set())
  const [query, setQuery] = useState('')
  const [kind, setKind] = useState<'all' | 'person' | 'group' | 'channel' | 'picked'>('all')

  useEffect(() => {
    if (chats.data) setPicked(new Set(chats.data.filter((c) => c.selected).map((c) => c.ref)))
  }, [chats.data])

  const visible = useMemo(() => {
    const q = query.trim().toLowerCase()
    return (chats.data ?? []).filter(
      (c) => (!q || c.name.toLowerCase().includes(q)) && (kind === 'all' || (kind === 'picked' ? picked.has(c.ref) : c.kind === kind)),
    )
  }, [chats.data, query, kind, picked])

  function toggle(ref: string) {
    setPicked((p) => {
      const next = new Set(p)
      if (next.has(ref)) next.delete(ref)
      else next.add(ref)
      return next
    })
  }

  function submit() {
    save.mutate(
      { id: source.id, body: { mode, chats: mode === 'all' ? [] : [...picked] } },
      {
        onSuccess: () => {
          toast.show('Chats saved')
          onClose()
        },
        onError: () => toast.show('Could not save the chats.', { tone: 'error' }),
      },
    )
  }

  return (
    <Dialog
      open
      size="lg"
      onClose={onClose}
      title="Choose chats"
      description="Decide which conversations Fidus may read."
      footer={
        <>
          {mode !== 'all' && <span className="mr-auto text-[13.5px] text-ink-3">{picked.size} {picked.size === 1 ? 'chat chosen' : 'chats chosen'}</span>}
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" onClick={submit} disabled={save.isPending || (mode !== 'all' && picked.size === 0 && mode === 'allow')}>Save</Button>
        </>
      }
    >
      <div className="flex items-center gap-3">
        <BrandTile brand={source.kind} size={40} />
        <span className="flex flex-col">
          <span className="text-[15px] font-semibold">{source.name}</span>
          <span className="text-[12.5px] text-muted">{chats.data ? `${chats.data.length} chats found` : 'Loading chats…'}</span>
        </span>
      </div>
      <fieldset className="flex min-w-0 flex-col gap-2.5">
        <legend className="pb-2.5 text-[13px] font-medium text-ink-3">Which chats does Fidus read?</legend>
        <div className="grid gap-2 sm:grid-cols-3">
          {MODES.map((m) => (
            <label key={m.value} className={cn('flex cursor-pointer items-start gap-2.5 rounded-[14px] border px-3.5 py-3 has-focus-visible:outline-2 has-focus-visible:outline-ink', mode === m.value ? 'border-[1.5px] border-ink bg-raised' : 'border-line-2 bg-surface')}>
              <input type="radio" name="mode" value={m.value} checked={mode === m.value} data-autofocus={m.value === source.filter_mode || undefined} onChange={() => setMode(m.value)} className="sr-only" />
              <span aria-hidden className={cn('mt-0.5 size-[18px] shrink-0 rounded-full', mode === m.value ? 'border-[5px] border-ink bg-canvas' : 'border-[1.5px] border-faint')} />
              <span className="flex flex-col gap-0.5"><span className="text-sm font-medium">{m.title}</span><span className="text-[12.5px] leading-[17px] text-muted">{m.hint}</span></span>
            </label>
          ))}
        </div>
      </fieldset>
      {mode !== 'all' && (
        <div className="flex flex-col gap-2.5">
          <div className="flex flex-wrap items-center gap-2">
            <label className="flex h-[38px] min-w-0 flex-[1_1_220px] items-center gap-2 rounded-xl border border-line-2 bg-[#121212] px-3">
              <Search aria-hidden className="size-[15px] text-muted" />
              <span className="sr-only">Search chats</span>
              <input name="q" value={query} onChange={(e) => setQuery(e.target.value)} placeholder="Search chats" className="min-w-0 flex-1 bg-transparent text-[13.5px] text-ink outline-none" />
            </label>
            <Segmented label="Chat type" size="sm" value={kind} onChange={setKind} options={[{ value: 'all', label: 'All' }, { value: 'person', label: 'People' }, { value: 'group', label: 'Groups' }, ...(source.kind === 'telegram' ? [{ value: 'channel' as const, label: 'Channels' }] : []), { value: 'picked', label: `Chosen · ${picked.size}` }]} />
          </div>
          {chats.isPending ? (
            <Skeleton className="h-60" />
          ) : (chats.data ?? []).length === 0 ? (
            <Empty title="No chats yet">Connect the source and Fidus will list its conversations here for you to choose.</Empty>
          ) : (
            <ul aria-label="Chats" className="flex max-h-[300px] flex-col gap-0.5 overflow-auto rounded-[14px] border border-hover bg-surface p-1">
              {visible.map((c) => {
                const on = picked.has(c.ref)
                return (
                  <li key={c.ref}>
                    <label className={cn('flex min-h-[52px] cursor-pointer items-center gap-3 rounded-xl px-2.5 py-1.5 has-focus-visible:outline-2 has-focus-visible:outline-ink', on && 'bg-[#202020]')}>
                      <input type="checkbox" checked={on} onChange={() => toggle(c.ref)} className="sr-only" />
                      <span className={cn('flex size-9 shrink-0 items-center justify-center rounded-full text-[13px] font-semibold', c.kind === 'group' ? 'bg-[#24303A]' : c.kind === 'channel' ? 'bg-[#2B2440]' : 'bg-line-2')}>
                        {c.kind === 'group' ? <Users aria-hidden className="size-3.5" /> : c.kind === 'channel' ? <Megaphone aria-hidden className="size-3.5" /> : c.name.slice(0, 1).toUpperCase()}
                      </span>
                      <span className="flex min-w-0 flex-1 flex-col">
                        <span className="truncate text-sm font-medium">{c.name}</span>
                        <span className="text-[12.5px] text-muted">{CHAT_KIND[c.kind] ?? 'Person'}{c.last_message_at ? ` · last message ${timeAgo(c.last_message_at)}` : ''}</span>
                      </span>
                      <span aria-hidden className={cn('flex size-5 shrink-0 items-center justify-center rounded-md', on ? 'bg-ink text-canvas' : 'border-[1.5px] border-faint')}>
                        {on && <Check className="size-3" strokeWidth={3} />}
                      </span>
                    </label>
                  </li>
                )
              })}
            </ul>
          )}
          <span className="text-[12.5px] leading-[17px] text-muted">
            {mode === 'allow' ? 'New chats are not read until you add them.' : 'New chats are read unless you block them.'}
          </span>
        </div>
      )}
    </Dialog>
  )
}
