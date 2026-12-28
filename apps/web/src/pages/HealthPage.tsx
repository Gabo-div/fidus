import { ArrowRight, CircleCheck, CircleX, Info, RefreshCw, TriangleAlert } from 'lucide-react'
import { Link } from 'react-router'
import type { Area, Issue, Severity } from '@/api/types/health'
import { useHealth } from '@/api/queries'
import { PageHeader } from '@/components/layout/PageHeader'
import { Button } from '@/components/ui/Button'
import { Empty, Skeleton } from '@/components/ui/Empty'
import { timeAgo } from '@/lib/dates'
import { cn } from '@/lib/utils'

const AREAS: { id: Area; label: string; page?: string }[] = [
  { id: 'settings', label: 'Settings' },
  { id: 'agents', label: 'Agents', page: 'Agents' },
  { id: 'sources', label: 'Sources', page: 'Sources' },
  { id: 'outputs', label: 'Outputs', page: 'Outputs' },
  { id: 'integrations', label: 'Integrations', page: 'Integrations' },
]

const RANK: Record<Severity, number> = { error: 0, warning: 1, info: 2 }

const ICON: Record<Severity, { icon: typeof Info; className: string; label: string }> = {
  error: { icon: CircleX, className: 'text-accent-ink', label: 'Error' },
  warning: { icon: TriangleAlert, className: 'text-[#E8C46A]', label: 'Warning' },
  info: { icon: Info, className: 'text-muted', label: 'Note' },
}

const count = (n: number, one: string) => `${n} ${one}${n === 1 ? '' : 's'}`

function headline(errors: number, warnings: number) {
  const parts = [errors && count(errors, 'error'), warnings && count(warnings, 'warning')].filter(Boolean)
  return parts.length ? parts.join(' and ') : 'Everything is set up'
}

function IssueRow({ issue, page }: { issue: Issue; page?: string }) {
  const { icon: Icon, className, label } = ICON[issue.severity]
  return (
    <li className="flex items-start gap-3 border-b border-[#242424] px-4 py-3.5 last:border-0">
      <Icon aria-label={label} className={cn('mt-0.5 size-[17px] shrink-0', className)} />
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <span className={cn('text-sm font-medium', issue.area === 'settings' && 'font-mono text-[13px]')}>{issue.subject}</span>
        <span className="text-[13.5px] leading-5 text-ink-2">{issue.message}</span>
        <span className="text-[13px] leading-5 text-muted">{issue.fix}</span>
      </div>
      {issue.link && (
        <Link
          to={issue.link}
          className="inline-flex h-8 shrink-0 items-center gap-1.5 rounded-full bg-hover px-3 text-[12.5px] font-medium text-ink no-underline hover:bg-[#2E2E2E]"
        >
          Open {page}
          <ArrowRight aria-hidden className="size-3.5" />
        </Link>
      )}
    </li>
  )
}

export default function HealthPage() {
  const health = useHealth()
  const report = health.data
  const bad = report ? report.errors + report.warnings : 0

  return (
    <div className="flex flex-col gap-4 p-4 md:p-7">
      <PageHeader
        title="Health"
        subtitle={report ? `Checked ${timeAgo(report.checked_at)}` : undefined}
        actions={
          <Button onClick={() => health.refetch()} disabled={health.isFetching}>
            <RefreshCw aria-hidden className={cn('size-4', health.isFetching && 'animate-spin')} />
            Check again
          </Button>
        }
      />
      <p className="max-w-[680px] text-[13px] leading-5 text-ink-3">
        What is missing or set up wrong: settings in the server&apos;s environment, and the agents, sources, outputs and integrations in Fidus. Agents and the
        whisper service are contacted to see if they answer.
      </p>
      {health.isPending ? (
        <Skeleton className="h-60" />
      ) : health.isError || !report ? (
        <Empty title="Could not run the checks" action={<Button onClick={() => health.refetch()}>Retry</Button>} />
      ) : (
        <div className="flex max-w-[860px] flex-col gap-6">
          <div
            className={cn(
              'flex items-center gap-3 rounded-2xl border px-4 py-3.5',
              report.errors ? 'border-[#47292A] bg-[#221919]' : bad ? 'border-[#3D3622] bg-[#221F15]' : 'border-[#28382D] bg-[#17201A]',
            )}
          >
            {bad ? <TriangleAlert aria-hidden className="size-5 text-[#E8C46A]" /> : <CircleCheck aria-hidden className="size-5 text-[#7FD3A1]" />}
            <span className="text-[15px] font-medium">{headline(report.errors, report.warnings)}</span>
          </div>
          {AREAS.map((area) => {
            const issues = report.issues.filter((i) => i.area === area.id).sort((a, b) => RANK[a.severity] - RANK[b.severity])
            if (!issues.length) return null
            return (
              <section key={area.id} aria-labelledby={`health-${area.id}`} className="flex flex-col gap-2.5">
                <h2 id={`health-${area.id}`} className="text-[13px] font-medium text-ink-3">
                  {area.label}
                </h2>
                <ul className="overflow-hidden rounded-2xl border border-line bg-[#1A1A1A]">
                  {issues.map((issue) => (
                    <IssueRow key={`${issue.subject}-${issue.message}`} issue={issue} page={area.page} />
                  ))}
                </ul>
              </section>
            )
          })}
        </div>
      )}
    </div>
  )
}
