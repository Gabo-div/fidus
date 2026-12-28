import { Download } from 'lucide-react'
import { useEffect, useId, useState } from 'react'
import { ApiError } from '@/api/client'
import { useApprovals, useDecideApproval } from '@/api/queries'
import { Button } from '@/components/ui/Button'
import type { Approval, ApprovalFile, ApprovalQuote } from '@/api/types/api'
import { fileSize } from '@/lib/utils'
import { Failure, Notice } from './parts'

const TOO_LATE = 'It was already decided or it expired.'

const FROM = { owner: 'from you', other: 'from someone else', unknown: 'from an unknown sender' }
// Any other kind of file is only a file to the owner.
const FILES: Record<string, string> = { image: 'a picture', voice: 'a voice note' }
// How the chat gets a waiting file, which is not what the file is.
const SENT_AS: Record<string, string> = {
  image: 'Sent as a photo',
  video: 'Sent as a video',
  voice: 'Sent as a voice note, as if you recorded it',
  audio: 'Sent as audio',
  document: 'Sent as a document',
  sticker: 'Sent as a small picture with no frame',
  gif: 'Sent as a GIF',
}

// useHeld is true for a second after a request appears or moves up the list, so that a click meant for what was there
// before approves nothing.
function useHeld(place: number) {
  const [ready, setReady] = useState<number>()
  useEffect(() => {
    const timer = setTimeout(() => setReady(place), 1000)
    return () => clearTimeout(timer)
  }, [place])
  return ready !== place
}

function useTimeLeft(until: string) {
  const [now, setNow] = useState(Date.now)
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 5000)
    return () => clearInterval(timer)
  }, [])
  const seconds = (Date.parse(until) - now) / 1000
  if (seconds <= 0) return 'Time is up'
  return seconds < 60 ? 'Less than a minute left' : `${Math.floor(seconds / 60)} min left`
}

// Words are a program's own, in a block that holds nothing of Fidus's.
function Words({ label, text }: { label: string; text: string }) {
  const id = useId()
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <span id={id} className="text-xs font-medium text-muted">
        {label}
      </span>
      {/* All of it, however long: what is approved must have been in sight. */}
      <div role="group" aria-labelledby={id} className="rounded-xl border border-line-2 bg-well px-3 py-2.5">
        <p dir="auto" className="text-sm leading-5 break-words whitespace-pre-wrap">
          {text}
        </p>
      </div>
    </div>
  )
}

// Quoted is the message the waiting one answers, which may be only a picture or a voice note.
function Quoted({ quoted: { by, text, files } }: { quoted: ApprovalQuote }) {
  const id = useId()
  return (
    <div role="group" aria-labelledby={id} className="flex min-w-0 flex-col gap-1.5">
      <span id={id} className="text-xs font-medium text-muted">
        It answers
      </span>
      <p className="text-[13px] leading-[18px] text-ink-2">
        A message {FROM[by]}
        {files.length > 0 && `, with ${files.map((kind) => FILES[kind] ?? 'a file').join(', ')}`}
      </p>
      {text && <Words label="Quoted text" text={text} />}
    </div>
  )
}

function Attachment({ id, file }: { id: number; file: ApprovalFile }) {
  const url = `/api/integrations/approvals/${id}/file`
  const [broken, setBroken] = useState(false)
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <span className="text-xs font-medium text-muted">File</span>
      <p className="text-[13px] leading-[18px] text-ink-2">{SENT_AS[file.kind] ?? 'Sent as a file'}</p>
      {/* The box has its height before the picture loads, and keeps it if it does not, so that nothing below moves under a pointer. */}
      {file.preview &&
        (broken ? (
          <p className="flex h-48 w-full items-center justify-center rounded-xl border border-line-2 bg-well text-[13px] text-muted">
            The picture could not be shown.
          </p>
        ) : (
          <img
            src={url}
            alt="Picture to be sent"
            onError={() => setBroken(true)}
            className="h-48 w-full rounded-xl border border-line-2 bg-well object-contain"
          />
        ))}
      <a href={url} download className="flex min-w-0 items-center gap-2 text-[13px] underline underline-offset-2">
        <Download aria-hidden className="size-3.5 shrink-0" />
        <bdi className="min-w-0 break-all">{file.name || 'File without a name'}</bdi>
        <span className="shrink-0 text-muted">{fileSize(file.size)}</span>
      </a>
    </div>
  )
}

type RequestProps = { approval: Approval; place: number; onOutcome: (said: string) => void }

function Request({ approval, place, onOutcome }: RequestProps) {
  const { id, kind, integration_id, integration_name: name, chat_name, chat_kind, source_name, text, quoted, file, expires_at } = approval
  const decide = useDecideApproval()
  const held = useHeld(place)
  const timeLeft = useTimeLeft(expires_at)
  const [sent, setSent] = useState(false)
  const titleId = useId()
  const send = kind === 'send'

  function answer(approve: boolean) {
    setSent(true)
    // Not mutate's callbacks: they are dropped with the card, which goes as soon as the answer is in.
    decide.mutateAsync({ id, approve, integrationId: integration_id }).then(
      (paused) => {
        if (!approve) onOutcome(paused ? `Refused for ${name}. It is now paused.` : `Refused for ${name}.`)
        else onOutcome(send ? `Approved. The message from ${name} is on its way.` : `Approved for ${name}.`)
      },
      (e: unknown) => {
        setSent(false)
        const status = e instanceof ApiError ? e.status : 0
        if (status === 404 || status === 409) onOutcome(TOO_LATE)
        else onOutcome(e instanceof ApiError ? e.message : 'Could not reach the server. Try again.')
      },
    )
  }

  return (
    <li aria-labelledby={titleId} className="flex min-w-0 flex-col gap-3 rounded-2xl border border-line-2 bg-[#1A1A1A] p-4">
      <p id={titleId} className="text-[15px] leading-6 break-words">
        <bdi className="font-semibold">{name}</bdi>{' '}
        {send ? (
          <>
            wants to write to <bdi className="font-semibold">{chat_name}</bdi>
            {chat_kind && <span className="text-muted"> ({chat_kind})</span>} from <bdi className="font-semibold">{source_name}</bdi>
          </>
        ) : (
          'wants to do this outside Fidus'
        )}
      </p>
      {text && <Words label={send ? 'Message' : 'What it says it will do'} text={text} />}
      {quoted && <Quoted quoted={quoted} />}
      {file && <Attachment id={id} file={file} />}
      <p className="text-xs text-muted">{timeLeft}</p>
      <div className="flex flex-wrap gap-2">
        <Button size="sm" variant="primary" aria-label={`${send ? 'Send it' : 'Approve'} for ${name}`} disabled={held || sent} onClick={() => answer(true)}>
          {send ? 'Send it' : 'Approve'}
        </Button>
        <Button size="sm" aria-label={`Refuse for ${name}`} disabled={held || sent} onClick={() => answer(false)}>
          Refuse
        </Button>
      </div>
      {!send && <p className="text-[12.5px] leading-[17px] text-muted">Fidus cannot check what the program does. Approve only if you just asked for this.</p>}
    </li>
  )
}

// Approvals is what waits for the owner, of every integration or of one. Each is decided on its own.
export function Approvals({ integrationId, watching }: { integrationId?: number; watching?: boolean }) {
  const approvals = useApprovals({ watching })
  const titleId = useId()
  const [outcome, setOutcome] = useState({ said: '', times: 0 })
  const waiting = (approvals.data ?? []).filter((a) => integrationId === undefined || a.integration_id === integrationId)
  const Heading = integrationId === undefined ? 'h2' : 'h3'

  return (
    <>
      {approvals.isLoadingError && (
        <div className="flex flex-wrap items-center gap-3">
          <Failure>Could not load what is waiting for you.</Failure>
          <Button size="sm" onClick={() => approvals.refetch()}>
            Retry
          </Button>
        </div>
      )}
      {waiting.length > 0 && (
        <section aria-labelledby={titleId} className="flex min-w-0 flex-col gap-2.5">
          <Heading id={titleId} className="text-[15px] font-semibold">
            Waiting for you
          </Heading>
          <ul className="flex flex-col gap-2.5">
            {waiting.map((a, place) => (
              <Request key={a.id} approval={a} place={place} onOutcome={(said) => setOutcome((o) => ({ said, times: o.times + 1 }))} />
            ))}
          </ul>
        </section>
      )}
      {outcome.said && (
        <Notice key={outcome.times}>
          {/* A reason from the server starts in lower case. */}
          <span className="block first-letter:uppercase">{outcome.said}</span>
        </Notice>
      )}
    </>
  )
}
