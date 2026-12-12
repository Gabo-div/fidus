import { ArrowUp, Check, Pencil, Trash2 } from 'lucide-react'
import { useMemo, useState, type FormEvent } from 'react'
import type { Fact } from '@/api/client'
import { useAreas, useConfirmFact, useCreateFact, useDeleteFact, useFacts, useSources, useUpdateFact } from '@/api/queries'
import { BrandIcon } from '@/components/brand/Brand'
import { PageHeader } from '@/components/layout/PageHeader'
import { AreaSelect } from '@/components/ui/AreaSelect'
import { Button } from '@/components/ui/Button'
import { Empty, Skeleton } from '@/components/ui/Empty'
import { StatusIcon } from '@/components/ui/Icons'
import { Segmented } from '@/components/ui/Segmented'
import { AreaTag, Count } from '@/components/ui/Tag'
import { Textarea } from '@/components/ui/Input'
import { useToast } from '@/components/ui/toast-context'
import { cn } from '@/lib/utils'

function Composer() {
  const create = useCreateFact()
  const areas = useAreas()
  const toast = useToast()
  const [text, setText] = useState('')
  const [area, setArea] = useState('')

  function submit(e?: FormEvent) {
    e?.preventDefault()
    if (!text.trim() || create.isPending) return
    create.mutate(
      { text: text.trim(), area: area.trim() },
      {
        onSuccess: () => {
          setText('')
          toast.show('Fact saved')
        },
        onError: () => toast.show('Could not save the fact.', { tone: 'error' }),
      },
    )
  }

  return (
    <form onSubmit={submit} className="flex flex-col rounded-[18px] border border-line-2 bg-card focus-within:border-[#3A3A3A]">
      <label htmlFor="fact-text" className="sr-only">
        New fact
      </label>
      <textarea
        id="fact-text"
        rows={2}
        maxLength={2000}
        value={text}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === 'Enter' && !e.shiftKey) {
            e.preventDefault()
            submit()
          }
        }}
        placeholder="Add something Fidus should remember…"
        className="min-h-16 w-full resize-none bg-transparent px-4 pt-3.5 pb-1.5 text-sm leading-5 text-ink outline-none placeholder:text-faint"
      />
      <div className="flex items-center gap-2 py-2 pr-2 pl-3">
        <AreaSelect label="Area" value={area} areas={areas} onChange={setArea} className="w-48 [&>div]:h-8 [&>div]:rounded-lg" />
        <span className="flex-1" />
        <span className="hidden text-xs text-muted sm:inline">Enter to save</span>
        <button
          type="submit"
          aria-label="Save"
          disabled={!text.trim() || create.isPending}
          className="flex size-[30px] items-center justify-center rounded-full bg-ink text-canvas disabled:opacity-40"
        >
          <ArrowUp aria-hidden className="size-4" strokeWidth={2.2} />
        </button>
      </div>
    </form>
  )
}

function FactRow({
  fact,
  sourceName,
  replaced = [],
}: {
  fact: Fact
  sourceName?: { name: string; kind: 'gmail' | 'telegram' | 'whatsapp' }
  replaced?: Fact[]
}) {
  const confirm = useConfirmFact()
  const update = useUpdateFact()
  const remove = useDeleteFact()
  const toast = useToast()
  const [editing, setEditing] = useState(false)
  const [text, setText] = useState(fact.text)
  const proposed = fact.status === 'proposed'
  const failed = () => toast.show('Could not save the fact.', { tone: 'error' })

  return (
    <li
      aria-label={fact.text}
      className={cn(
        'flex flex-wrap items-center gap-x-4 gap-y-3 px-4 py-3',
        proposed ? 'rounded-xl border border-[#47292A] bg-[#221919]' : 'border-b border-[#242424] last:border-0',
      )}
    >
      <div className="flex min-w-0 flex-[1_1_300px] flex-col gap-1.5">
        {editing ? (
          <form
            className="flex flex-col gap-2"
            onSubmit={(e) => {
              e.preventDefault()
              if (!text.trim()) return
              update.mutate({ id: fact.id, body: { text: text.trim() } }, { onSuccess: () => setEditing(false), onError: failed })
            }}
          >
            <Textarea aria-label="Fact text" autoFocus value={text} maxLength={2000} onChange={(e) => setText(e.target.value)} className="min-h-16" />
            <div className="flex gap-2">
              <Button size="sm" variant="primary" type="submit" disabled={!text.trim()}>
                Save
              </Button>
              <Button
                size="sm"
                variant="ghost"
                onClick={() => {
                  setText(fact.text)
                  setEditing(false)
                }}
              >
                Cancel
              </Button>
            </div>
          </form>
        ) : (
          <p className="text-sm leading-5 whitespace-pre-wrap">{fact.text}</p>
        )}
        {replaced.length > 0 && (
          <div className="flex flex-col gap-1 rounded-lg bg-black/20 px-3 py-2">
            <span className="text-xs font-medium text-muted">Replaces {replaced.length} facts</span>
            <ul className="flex flex-col gap-0.5">
              {replaced.map((r) => (
                <li key={r.id} className="text-[13px] leading-5 text-ink-3 line-through decoration-white/20">
                  {r.text}
                </li>
              ))}
            </ul>
          </div>
        )}
        <div className="flex flex-wrap items-center gap-2 text-xs text-muted">
          <AreaTag area={fact.area} />
          {sourceName && (
            <span className="flex items-center gap-1.5">
              <BrandIcon brand={sourceName.kind} size={12} />
              from {sourceName.name}
            </span>
          )}
        </div>
      </div>
      {!editing && (
        <div className="flex items-center gap-1.5">
          {proposed && (
            <Button size="sm" variant="primary" onClick={() => confirm.mutate(fact.id, { onSuccess: () => toast.show('Fact confirmed'), onError: failed })}>
              <Check aria-hidden className="size-3.5" strokeWidth={2.4} /> Confirm
            </Button>
          )}
          <Button size="icon-sm" variant="ghost" aria-label="Edit the fact" onClick={() => setEditing(true)}>
            <Pencil aria-hidden className="size-3.5" />
          </Button>
          {proposed ? (
            <Button size="sm" onClick={() => remove.mutate(fact.id, { onError: failed })}>
              Dismiss
            </Button>
          ) : (
            <Button size="icon-sm" variant="ghost" aria-label="Delete the fact" onClick={() => remove.mutate(fact.id, { onError: failed })}>
              <Trash2 aria-hidden className="size-3.5" />
            </Button>
          )}
        </div>
      )}
    </li>
  )
}

export default function MemoryPage() {
  const facts = useFacts()
  const sources = useSources()
  const [area, setArea] = useState('')
  const areas = useMemo(() => [...new Set((facts.data ?? []).map((f) => f.area).filter(Boolean))].sort(), [facts.data])
  const visible = (facts.data ?? []).filter((f) => !area || f.area === area)
  const proposed = visible.filter((f) => f.status === 'proposed')
  const confirmed = visible.filter((f) => f.status === 'confirmed')
  const sourceOf = (f: Fact) => {
    const s = (sources.data ?? []).find((x) => x.id === f.source_id)
    return s ? { name: s.name, kind: s.kind } : undefined
  }

  return (
    <div className="flex flex-col gap-4 p-7">
      <PageHeader
        title="Memory"
        subtitle="What Fidus knows about you. Nothing gets in until you confirm it."
        actions={
          areas.length > 0 && (
            <Segmented
              label="Filter by area"
              size="sm"
              value={area}
              onChange={setArea}
              options={[{ value: '', label: 'All' }, ...areas.map((a) => ({ value: a, label: a }))]}
            />
          )
        }
      />
      <div className="mx-auto flex w-full max-w-[760px] flex-col gap-7 pt-3">
        <Composer />
        {facts.isPending && <Skeleton className="h-40" />}
        {facts.isError && <Empty title="Could not load memory" action={<Button onClick={() => facts.refetch()}>Retry</Button>} />}
        {proposed.length > 0 && (
          <section aria-labelledby="pending" className="flex flex-col gap-2.5">
            <div className="flex items-center gap-2">
              <StatusIcon status="review" color="#FF8A8A" />
              <h2 id="pending" className="text-[13px] font-medium">
                To confirm
              </h2>
              <Count value={proposed.length} tone="accent" />
            </div>
            <ul className="flex flex-col gap-2">
              {proposed.map((f) => (
                <FactRow key={f.id} fact={f} sourceName={sourceOf(f)} replaced={(facts.data ?? []).filter((x) => f.replaces.includes(x.id))} />
              ))}
            </ul>
          </section>
        )}
        {facts.data && (
          <section aria-labelledby="confirmed" className="flex flex-col gap-2.5">
            <div className="flex items-center gap-2">
              <StatusIcon status="done" color="#9A9A9A" />
              <h2 id="confirmed" className="text-[13px] font-medium">
                Confirmed
              </h2>
              <span className="text-xs text-muted">{confirmed.length}</span>
            </div>
            {confirmed.length === 0 ? (
              <Empty title="No confirmed facts yet">Write above something Fidus should remember, or confirm what your sources suggest.</Empty>
            ) : (
              <ul className="flex flex-col rounded-xl border border-line bg-[#1A1A1A]">
                {confirmed.map((f) => (
                  <FactRow key={f.id} fact={f} sourceName={sourceOf(f)} />
                ))}
              </ul>
            )}
          </section>
        )}
      </div>
    </div>
  )
}
