import { useState, type FormEvent } from 'react'
import { ApiError, type Source } from '@/api/client'
import { useConnectWithFields, useSourceManifest } from '@/api/queries'
import { BrandTile } from '@/components/brand/Brand'
import { SOURCE_KINDS } from '@/components/tasks/sourceMeta'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Field } from '@/components/ui/Field'
import { Input } from '@/components/ui/Input'
import { useToast } from '@/components/ui/toast-context'
import { TOKEN_SOURCES, type TokenKind } from '@/lib/tokenSources'

// TokenDialog connects a source that signs in with a token or key the owner pastes; the server checks it first.
export function TokenDialog({ source, onClose }: { source: Source & { kind: TokenKind }; onClose: () => void }) {
  const spec = TOKEN_SOURCES[source.kind]
  const label = SOURCE_KINDS[source.kind].label
  const connect = useConnectWithFields()
  const manifest = useSourceManifest(source.id, !!spec.manifest)
  const toast = useToast()
  const [values, setValues] = useState<Record<string, string>>({})
  const [error, setError] = useState('')
  const complete = spec.fields.every((f) => values[f.name]?.trim())

  function submit(e: FormEvent) {
    e.preventDefault()
    if (!complete) return
    setError('')
    const fields = Object.fromEntries(spec.fields.map((f) => [f.name, values[f.name].trim()]))
    connect.mutate(
      { id: source.id, fields },
      {
        onSuccess: () => {
          toast.show(`${source.name} is connected`)
          onClose()
        },
        onError: (err) => setError(err instanceof ApiError && err.status === 422 ? err.message : `Could not reach ${label} to check these details. Try again.`),
      },
    )
  }

  return (
    <Dialog
      open
      size="lg"
      onClose={onClose}
      title={`Connect ${label}`}
      description="Fidus only reads. What you paste is checked with the service and stored encrypted."
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form="token-source" disabled={!complete || connect.isPending}>
            {connect.isPending ? 'Checking…' : 'Connect'}
          </Button>
        </>
      }
    >
      <form id="token-source" onSubmit={submit} className="flex flex-col gap-[18px]">
        <div className="flex items-center gap-3">
          <BrandTile brand={source.kind} size={40} />
          <span className="text-[15px] font-semibold">{source.name}</span>
        </div>
        <ol className="flex list-decimal flex-col gap-1.5 pl-5 text-[13.5px] leading-5 text-ink-3">
          {spec.steps.map((s) => (
            <li key={s.text}>
              {s.text}{' '}
              {s.link && (
                <a href={s.link} target="_blank" rel="noreferrer noopener" className="break-all text-ink underline underline-offset-2">
                  {s.link.replace(/^https:\/\//, '')}
                </a>
              )}
            </li>
          ))}
        </ol>
        {spec.manifest && (
          <Field id="token-manifest" label="App manifest" hint="Copy it into Slack when it asks for the manifest.">
            <textarea
              id="token-manifest"
              readOnly
              value={manifest.data?.manifest ?? (manifest.isError ? 'Could not load the manifest.' : 'Loading…')}
              rows={8}
              onFocus={(e) => e.currentTarget.select()}
              className="resize-none rounded-xl border border-line-2 bg-surface px-3 py-2 font-mono text-[12px] leading-4 text-ink-3"
            />
          </Field>
        )}
        {spec.fields.map((f, i) => (
          <Field key={f.name} id={`token-${f.name}`} label={f.label} hint={f.hint}>
            <Input
              id={`token-${f.name}`}
              type={f.type}
              inputMode={f.inputMode}
              autoComplete="off"
              spellCheck={false}
              required
              maxLength={4096}
              placeholder={f.placeholder}
              data-autofocus={i === 0 || undefined}
              value={values[f.name] ?? ''}
              onChange={(e) => setValues((v) => ({ ...v, [f.name]: e.target.value }))}
            />
          </Field>
        ))}
        {error && (
          <p role="alert" className="rounded-xl bg-[#2A1717] px-3.5 py-2.5 text-[13px] text-accent-ink">
            {error}
          </p>
        )}
      </form>
    </Dialog>
  )
}
