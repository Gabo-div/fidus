import { useState, type FormEvent, type ReactNode } from 'react'
import { ApiError, type Source } from '@/api/client'
import type { TestResponse } from '@/api/types/api'
import { useConnectWithFields, useTestSource } from '@/api/queries'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Field } from '@/components/ui/Field'
import { Input, Textarea } from '@/components/ui/Input'
import { useToast } from '@/components/ui/toast-context'

const METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'QUERY']
// Methods that only read; any other needs the owner's consent, which the server checks too.
const SAFE = new Set(['GET', 'HEAD', 'OPTIONS', 'QUERY'])
const NAMES = ['method', 'url', 'headers', 'body', 'script'] as const
type Name = (typeof NAMES)[number]

const SCRIPT_HINT = `function transform(response, context) {
  // response: { status, headers, body, json }
  // context: { cursor, since }
  return {
    messages: response.json.items.map(i => ({ id: i.id, text: i.body })),
    cursor: response.json.next
  }
}`

const mono = 'font-mono text-[12.5px] leading-5'

function size(bytes: number) {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`
}

// FeedDialog connects a source whose request the owner writes in full; the server sends it once to check it.
export function FeedDialog({ source, onClose }: { source: Source; onClose: () => void }) {
  const connect = useConnectWithFields()
  const test = useTestSource()
  const toast = useToast()
  const [values, setValues] = useState<Record<Name, string>>({ method: 'GET', url: '', headers: '', body: '', script: '' })
  const [consent, setConsent] = useState(false)
  const [error, setError] = useState('')
  const [result, setResult] = useState<TestResponse | null>(null)
  const method = values.method.trim().toUpperCase()
  const writes = method !== '' && !SAFE.has(method)
  const ready = values.url.trim() !== '' && (!writes || consent)

  function fields() {
    const out: Record<string, string> = {}
    for (const name of NAMES) {
      const v = name === 'method' ? method : name === 'url' ? values.url.trim() : values[name]
      if (v.trim()) out[name] = v
    }
    if (writes && consent) out.unsafe = 'allow'
    return out
  }

  const set = (name: Name) => (e: { target: { value: string } }) => setValues((v) => ({ ...v, [name]: e.target.value }))
  const reason = (err: unknown) => (err instanceof ApiError && err.status === 422 ? err.message : 'Could not reach Fidus to send the request. Try again.')

  function runTest() {
    setError('')
    setResult(null)
    test.mutate({ id: source.id, fields: fields() }, { onSuccess: setResult, onError: (err) => setError(reason(err)) })
  }

  function submit(e: FormEvent) {
    e.preventDefault()
    if (!ready) return
    setError('')
    connect.mutate(
      { id: source.id, fields: fields() },
      {
        onSuccess: () => {
          toast.show(`${source.name} is connected`)
          onClose()
        },
        onError: (err) => setError(err instanceof ApiError && err.status === 422 ? err.message : 'Could not reach the address to check it. Try again.'),
      },
    )
  }

  return (
    <Dialog
      open
      size="xl"
      onClose={onClose}
      title="Connect API or feed"
      description="Fidus sends this request on every sync and reads what comes back. It is stored encrypted."
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button onClick={runTest} disabled={!ready || test.isPending}>
            {test.isPending ? 'Sending…' : 'Test request'}
          </Button>
          <Button variant="primary" type="submit" form="feed-source" disabled={!ready || connect.isPending}>
            {connect.isPending ? 'Checking…' : 'Connect'}
          </Button>
        </>
      }
    >
      <form id="feed-source" onSubmit={submit} className="flex flex-col gap-[18px]">
        <div className="grid gap-[18px] lg:grid-cols-2 lg:gap-6">
          <div className="flex min-w-0 flex-col gap-[18px]">
            <p className="text-[13.5px] leading-5 text-ink-3">
              RSS, Atom and JSON Feed are read as they are. Any other answer needs a script, unless it is JSON shaped like{' '}
              <code className={mono}>{'{"messages": [{"id", "text"}], "cursor"}'}</code>. Write <code className={mono}>{'{{cursor}}'}</code> or{' '}
              <code className={mono}>{'{{since}}'}</code> in the address or body to send the last cursor or the date of the newest message.
            </p>
            <div className="grid grid-cols-[7.5rem_1fr] gap-3">
              <Field id="feed-method" label="Method">
                <Input
                  id="feed-method"
                  list="feed-methods"
                  autoComplete="off"
                  spellCheck={false}
                  maxLength={20}
                  value={values.method}
                  onChange={set('method')}
                />
                <datalist id="feed-methods">
                  {METHODS.map((m) => (
                    <option key={m} value={m} />
                  ))}
                </datalist>
              </Field>
              <Field id="feed-url" label="Address">
                <Input
                  id="feed-url"
                  type="text"
                  inputMode="url"
                  autoComplete="off"
                  spellCheck={false}
                  required
                  maxLength={4096}
                  placeholder="https://…"
                  data-autofocus
                  value={values.url}
                  onChange={set('url')}
                />
              </Field>
            </div>
            {writes && (
              <div className="flex flex-col gap-2 rounded-xl bg-warn-soft px-3.5 py-2.5 text-[13px] text-warn">
                <p>A {method} request may change data in that service, and Fidus sends it on every sync. It is never sent just to list chats.</p>
                <label className="flex items-center gap-2">
                  <input type="checkbox" checked={consent} onChange={(e) => setConsent(e.target.checked)} className="size-[15px] accent-warn" />
                  This request only reads; send it anyway
                </label>
              </div>
            )}
            <Field id="feed-headers" label="Headers" hint='One per line, as "Name: value". Sent only to this host.'>
              <Textarea
                id="feed-headers"
                rows={3}
                spellCheck={false}
                autoComplete="off"
                placeholder="Authorization: Bearer …"
                className={mono}
                value={values.headers}
                onChange={set('headers')}
              />
            </Field>
            <Field id="feed-body" label="Body" hint="Optional. JSON bodies are sent as application/json unless a header says otherwise.">
              <Textarea id="feed-body" rows={4} spellCheck={false} className={mono} value={values.body} onChange={set('body')} />
            </Field>

            <Field id="feed-script" label="Script" hint="Optional JavaScript. It has no network, files or timers, and stops after 2 seconds.">
              <Textarea
                id="feed-script"
                rows={12}
                spellCheck={false}
                placeholder={SCRIPT_HINT}
                className={mono}
                value={values.script}
                onChange={set('script')}
              />
            </Field>
          </div>
          <TestOutput result={result} pending={test.isPending} />
        </div>
        {error && (
          <p role="alert" className="rounded-xl bg-danger-soft px-3.5 py-2.5 text-[13px] text-accent-ink">
            {error}
          </p>
        )}
        {result && <ScriptOutput result={result} />}
      </form>
    </Dialog>
  )
}

const panel = 'flex min-w-0 flex-col gap-3 rounded-xl border border-line-2 p-3.5'

// A status of 0 means the request never got an answer, so its error belongs with the request, not the reading.
const unanswered = (r: TestResponse) => r.status === 0

function TestOutput({ result, pending }: { result: TestResponse | null; pending: boolean }) {
  if (!result) {
    return (
      <section aria-label="Test output" className={`${panel} items-center justify-center text-center text-[13px] text-muted`}>
        {pending ? 'Sending the request…' : 'Press Test request to send it once and see the answer here. Nothing is saved.'}
      </section>
    )
  }
  const ok = result.status >= 200 && result.status < 300
  return (
    <section aria-label="Test output" className={panel}>
      <dl className="flex flex-wrap gap-x-5 gap-y-1 text-[13px]">
        <Stat label="Status">
          <span className={ok ? 'text-ok' : 'text-accent-ink'}>{result.status || '—'}</span>
        </Stat>
        <Stat label="Time">{`${result.duration_ms} ms`}</Stat>
        <Stat label="Size">{size(result.size)}</Stat>
        {result.content_type && <Stat label="Type">{result.content_type}</Stat>}
      </dl>
      {unanswered(result) && result.error && (
        <p role="alert" className="rounded-lg bg-danger-soft px-3 py-2 text-[13px] text-accent-ink">
          {result.error}
        </p>
      )}
      <h3 className="text-[13px] text-ink-3">Answer{result.clipped && ' (only the start is shown)'}</h3>
      <pre className={`min-h-40 flex-1 overflow-auto rounded-lg bg-well p-3 whitespace-pre-wrap break-all text-ink-3 lg:max-h-[34rem] ${mono}`}>
        {result.body || '(empty)'}
      </pre>
    </section>
  )
}

function ScriptOutput({ result }: { result: TestResponse }) {
  if (unanswered(result)) return null
  const messages = result.messages ?? []
  const logs = result.logs ?? []
  return (
    <section aria-label="Script output" className={panel}>
      {result.error ? (
        <p role="alert" className="rounded-lg bg-danger-soft px-3 py-2 text-[13px] text-accent-ink">
          {result.error}
        </p>
      ) : (
        <>
          <h3 className="text-[13px] text-ink-3">
            From that answer, Fidus would read {messages.length} message{messages.length === 1 ? '' : 's'}
            {result.cursor && (
              <>
                {' '}
                and keep the cursor <code className={mono}>{result.cursor}</code>
              </>
            )}
          </h3>
          {messages.length > 0 && (
            <ul className="grid max-h-80 gap-2 overflow-auto md:grid-cols-2">
              {messages.map((m) => (
                <li key={m.id} className="rounded-lg bg-hover px-3 py-2 text-[13px]">
                  <p className="text-[12px] text-muted">{[m.chat_name, m.from, new Date(m.at).toLocaleString()].filter(Boolean).join(' · ')}</p>
                  {m.subject && <p className="font-semibold">{m.subject}</p>}
                  <p className="whitespace-pre-wrap break-words">{m.text}</p>
                </li>
              ))}
            </ul>
          )}
        </>
      )}
      {logs.length > 0 && (
        <div>
          <h3 className="text-[13px] text-ink-3">Script log</h3>
          <pre className={`mt-1 max-h-40 overflow-auto rounded-lg bg-well p-3 text-ink-3 ${mono}`}>{logs.join('\n')}</pre>
        </div>
      )}
    </section>
  )
}

function Stat({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex gap-1.5">
      <dt className="text-muted">{label}</dt>
      <dd>{children}</dd>
    </div>
  )
}
