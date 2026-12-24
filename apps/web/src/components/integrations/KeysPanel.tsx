import { useId, useState } from 'react'
import { useIssueKey } from '@/api/queries'
import type { Integration, IssueKeyRequest } from '@/api/types/api'
import { Button } from '@/components/ui/Button'
import { formatDue, timeAgo } from '@/lib/dates'
import { Choice, legend } from './Choice'
import { CodeStep } from './CodeStep'
import { Failure, Focused, Section } from './parts'
import { SecretStep } from './SecretStep'
import { unsure, useWithCode } from './useWithCode'

const KEEP = [
  { hours: 0, label: 'End it now' },
  { hours: 1, label: 'Keep it for 1 hour' },
  { hours: 24, label: 'Keep it for 24 hours' },
]

type Props = { integration: Integration; onNew: () => void; onRevoke: () => void }

export function KeysPanel({ integration: { keys, last_seen_at }, onNew, onRevoke }: Props) {
  return (
    <Section title="Keys">
      <p className="text-[13px] text-ink-2">
        {!keys.length ? 'It has no key, so it cannot connect.' : last_seen_at ? `Last seen ${timeAgo(last_seen_at)}.` : 'No current key has been used yet.'}
      </p>
      {keys.length > 0 && (
        <ul aria-label="Keys" className="flex flex-col gap-2">
          {keys.map((k) => (
            <li key={k.id} className="flex flex-col rounded-xl border border-line-2 px-3 py-2 text-[13px]">
              <span>
                Created {formatDue(k.created_at)} · {k.last_used_at ? `last used ${timeAgo(k.last_used_at)}` : 'never used'}
              </span>
              {k.expires_at && <span className="text-accent-ink">Being replaced. Stops working {formatDue(k.expires_at)}.</span>}
            </li>
          ))}
        </ul>
      )}
      <div className="flex flex-wrap gap-2.5">
        <Button size="sm" onClick={onNew}>
          New key
        </Button>
        {keys.length > 0 && (
          <Button size="sm" variant="danger" onClick={onRevoke}>
            Revoke all keys
          </Button>
        )}
      </div>
    </Section>
  )
}

// onLock keeps the sheet open while a key may be on its way or on screen: it cannot be shown again.
type NewKeyProps = { integration: Integration; onLock: (locked: boolean) => void; onDone: () => void }

export function NewKey({ integration: { id, name, keys }, onLock, onDone }: NewKeyProps) {
  const radios = useId()
  const issue = useIssueKey()
  const flow = useWithCode(async (body: IssueKeyRequest) => {
    onLock(true)
    try {
      await issue.mutateAsync({ id, body })
    } catch (e) {
      onLock(false)
      throw e
    }
  })
  const [keep, setKeep] = useState(0)

  if (issue.data)
    return (
      <SecretStep
        name={name}
        secret={issue.data.secret}
        onDone={() => {
          issue.reset()
          onLock(false)
          onDone()
        }}
      />
    )
  if (flow.code.open) return <CodeStep error={flow.code.error} pending={flow.pending} onSubmit={flow.code.submit} onCancel={flow.code.cancel} />

  return (
    <Focused>
      {keys.length > 0 ? (
        <fieldset className="flex min-w-0 flex-col gap-2.5">
          <legend className={legend}>What happens to the current key</legend>
          {KEEP.map((k) => (
            <Choice key={k.hours} type="radio" name={radios} label={k.label} checked={keep === k.hours} onChange={() => setKeep(k.hours)} />
          ))}
        </fieldset>
      ) : (
        <p className="text-sm leading-5 text-ink-2">The new key is shown once, right after it is created.</p>
      )}
      {keys.length > 1 && <p className="text-[12.5px] text-muted">A key that was already being replaced ends now.</p>}
      {flow.error && (
        <Failure>
          {flow.error}
          {unsure(issue.error, issue.variables?.body.code) &&
            ' A new key may have been issued all the same, and any old one may have stopped working. It cannot be shown again, so create another one.'}
        </Failure>
      )}
      <div className="flex justify-end">
        <Button variant="primary" disabled={flow.pending} onClick={() => flow.send({ keep_old_hours: keys.length ? keep : 0 })}>
          Create key
        </Button>
      </div>
    </Focused>
  )
}
