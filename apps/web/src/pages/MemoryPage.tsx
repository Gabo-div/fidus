import { ArrowUp, Check, Pencil, Trash2 } from 'lucide-react'
import { useMemo, useState, type FormEvent } from 'react'
import type { Fact } from '@/api/client'
import { useAreas, useConfirmFact, useCreateFact, useDeleteFact, useFacts, useProviders, useSources } from '@/api/queries'
import { BrandIcon } from '@/components/brand/Brand'
import { EditFactDialog } from '@/components/memory/EditFactDialog'
import { PageHeader } from '@/components/layout/PageHeader'
import { AreaSelect } from '@/components/ui/AreaSelect'
import { Button } from '@/components/ui/Button'
import { Empty, Skeleton } from '@/components/ui/Empty'
import { StatusIcon } from '@/components/ui/Icons'
import { Input } from '@/components/ui/Input'
import { Select } from '@/components/ui/Select'
import { AreaTag, Count } from '@/components/ui/Tag'
import { useToast } from '@/components/ui/toast-context'
import { agentsThatSee } from '@/lib/lanes'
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
        <AreaSelect label="Area of the new fact" value={area} areas={areas} onChange={setArea} className="w-48 [&>div]:h-8 [&>div]:rounded-lg" />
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
  onEdit,
}: {
  fact: Fact
  sourceName?: { name: string; kind: 'gmail' | 'telegram' | 'whatsapp' }
  replaced?: Fact[]
  onEdit: () => void
}) {
  const confirm = useConfirmFact()
  const remove = useDeleteFact()
  const toast = useToast()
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
        <p className="text-sm leading-5 whitespace-pre-wrap">{fact.text}</p>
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
          {sourceName ? (
            <span className="flex items-center gap-1.5">
              <BrandIcon brand={sourceName.kind} size={12} />
              from {sourceName.name}
            </span>
          ) : (
            fact.source_id === null && <span>added by hand</span>
          )}
        </div>
      </div>
      <div className="flex items-center gap-1.5">
        {proposed && (
          <Button size="sm" variant="primary" onClick={() => confirm.mutate(fact.id, { onSuccess: () => toast.show('Fact confirmed'), onError: failed })}>
            <Check aria-hidden className="size-3.5" strokeWidth={2.4} /> Confirm
          </Button>
        )}
        <Button size="icon-sm" variant="ghost" aria-label="Edit the fact" onClick={onEdit}>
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
    </li>
  )
}

type Sort = 'newest' | 'oldest' | 'edited' | 'area'

const SORTS: { value: Sort; label: string }[] = [
  { value: 'newest', label: 'Newest first' },
  { value: 'oldest', label: 'Oldest first' },
  { value: 'edited', label: 'Recently edited' },
  { value: 'area', label: 'Area' },
]

const time = (iso: string) => new Date(iso).getTime()

function compare(sort: Sort) {
  return (a: Fact, b: Fact) => {
    switch (sort) {
      case 'oldest':
        return time(a.created_at) - time(b.created_at) || a.id - b.id
      case 'edited':
        return time(b.updated_at) - time(a.updated_at) || b.id - a.id
      case 'area':
        return (a.area || '\uffff').localeCompare(b.area || '\uffff', 'en') || time(b.created_at) - time(a.created_at)
      default:
        return time(b.created_at) - time(a.created_at) || b.id - a.id
    }
  }
}

const countOf = (list: Fact[], keep: (f: Fact) => boolean) => list.filter(keep).length

export default function MemoryPage() {
  const facts = useFacts()
  const sources = useSources()
  const providers = useProviders()
  const [query, setQuery] = useState('')
  const [area, setArea] = useState('all')
  const [source, setSource] = useState('all')
  const [agent, setAgent] = useState('all')
  const [sort, setSort] = useState<Sort>('newest')
  const [editing, setEditing] = useState<Fact | null>(null)
  const all = useMemo(() => facts.data ?? [], [facts.data])
  const sourceList = useMemo(() => sources.data ?? [], [sources.data])
  const providerList = useMemo(() => providers.data ?? [], [providers.data])

  const areas = useMemo(() => [...new Set(all.map((f) => f.area))].sort((a, b) => (a || '\uffff').localeCompare(b || '\uffff', 'en')), [all])
  const visible = useMemo(() => {
    const q = query.trim().toLowerCase()
    return all
      .filter((f) => !q || f.text.toLowerCase().includes(q) || f.area.toLowerCase().includes(q))
      .filter((f) => area === 'all' || f.area === area)
      .filter((f) => source === 'all' || (source === 'hand' ? f.source_id == null : f.source_id === Number(source)))
      .filter((f) => agent === 'all' || agentsThatSee(f, sourceList, providerList).includes(Number(agent)))
      .sort(compare(sort))
  }, [all, query, area, source, agent, sort, sourceList, providerList])
  const filtered = visible.length !== all.length
  const proposed = visible.filter((f) => f.status === 'proposed')
  const confirmed = visible.filter((f) => f.status === 'confirmed')
  const sourceOf = (f: Fact) => {
    const s = sourceList.find((x) => x.id === f.source_id)
    return s ? { name: s.name, kind: s.kind } : undefined
  }
  const row = (f: Fact) => (
    <FactRow key={f.id} fact={f} sourceName={sourceOf(f)} replaced={all.filter((x) => f.replaces.includes(x.id))} onEdit={() => setEditing(f)} />
  )

  return (
    <div className="flex flex-col gap-4 p-7">
      <PageHeader title="Memory" subtitle="What Fidus knows about you. Nothing gets in until you confirm it." />
      <div className="mx-auto flex w-full max-w-[760px] flex-col gap-7 pt-3">
        <Composer />
        {all.length > 0 && (
          <div className="flex flex-col gap-2.5">
            <Input type="search" aria-label="Search facts" placeholder="Search facts…" value={query} onChange={(e) => setQuery(e.target.value)} />
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
              <Select
                label="Area"
                value={area}
                onChange={setArea}
                options={[
                  { value: 'all', label: 'All areas' },
                  ...areas.map((a) => ({ value: a, label: `${a || 'No area'} (${countOf(all, (f) => f.area === a)})` })),
                ]}
              />
              <Select
                label="Source"
                value={source}
                onChange={setSource}
                options={[
                  { value: 'all', label: 'All sources' },
                  { value: 'hand', label: `Added by hand (${countOf(all, (f) => f.source_id == null)})` },
                  ...sourceList
                    .filter((s) => all.some((f) => f.source_id === s.id))
                    .map((s) => ({ value: String(s.id), label: `${s.name} (${countOf(all, (f) => f.source_id === s.id)})` })),
                ]}
              />
              <Select
                label="Seen by"
                value={agent}
                onChange={setAgent}
                options={[{ value: 'all', label: 'Any agent' }, ...providerList.map((p) => ({ value: String(p.id), label: `Seen by ${p.name}` }))]}
              />
              <Select label="Sort" value={sort} onChange={(v) => setSort(v as Sort)} options={SORTS} />
            </div>
            {filtered && (
              <div className="flex items-center gap-2 text-xs text-muted">
                <span>
                  {visible.length} of {all.length}
                </span>
                <button
                  type="button"
                  className="underline underline-offset-2 hover:text-ink-2"
                  onClick={() => {
                    setQuery('')
                    setArea('all')
                    setSource('all')
                    setAgent('all')
                  }}
                >
                  Clear filters
                </button>
              </div>
            )}
          </div>
        )}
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
            <ul aria-label="Facts to confirm" className="flex flex-col gap-2">
              {proposed.map(row)}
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
              filtered ? (
                <Empty title="No confirmed facts match">Change or clear the filters.</Empty>
              ) : (
                <Empty title="No confirmed facts yet">Write above something Fidus should remember, or confirm what your sources suggest.</Empty>
              )
            ) : (
              <ul aria-label="Confirmed facts" className="flex flex-col rounded-xl border border-line bg-[#1A1A1A]">
                {confirmed.map(row)}
              </ul>
            )}
          </section>
        )}
      </div>
      {editing && <EditFactDialog key={editing.id} fact={editing} sources={sourceList} providers={providerList} onClose={() => setEditing(null)} />}
    </div>
  )
}
