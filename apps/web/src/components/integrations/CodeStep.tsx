import { useEffect, useRef, useState, type FormEvent } from 'react'
import { Button } from '@/components/ui/Button'
import { OtpInput } from '@/components/ui/OtpInput'

type Props = { error: string | undefined; pending: boolean; onSubmit: (code: string) => void; onCancel: () => void }

// CodeStep asks for the authenticator code a change needs. It goes inside the caller's dialog.
export function CodeStep({ error, pending, onSubmit, onCancel }: Props) {
  const [code, setCode] = useState('')
  const [wasPending, setWasPending] = useState(pending)
  const boxes = useRef<HTMLFieldSetElement>(null)
  // Still here once the answer is in means the code did not do it, so it is typed again.
  if (wasPending !== pending) {
    setWasPending(pending)
    if (!pending) setCode('')
  }

  useEffect(() => {
    if (!pending) boxes.current?.querySelector('input')?.focus()
  }, [pending])

  function submit(e: FormEvent) {
    e.preventDefault()
    if (!pending && code.length === 6) onSubmit(code)
  }

  return (
    <form onSubmit={submit} className="flex flex-col gap-[18px]">
      <fieldset ref={boxes} className="flex min-w-0 flex-col gap-2">
        <legend className="pb-2 text-[13px] font-medium text-ink-3">Verification code</legend>
        <OtpInput value={code} onChange={setCode} invalid={!!error} disabled={pending} />
        <span className="text-[12.5px] text-muted">The code from your authenticator app. Each one works once.</span>
      </fieldset>
      {error && (
        <p role="alert" className="text-[13px] text-accent-ink first-letter:uppercase">
          {error}
        </p>
      )}
      <div className="flex flex-wrap justify-end gap-2.5">
        <Button onClick={onCancel} disabled={pending}>
          Cancel
        </Button>
        <Button variant="primary" type="submit" disabled={pending || code.length !== 6}>
          Confirm
        </Button>
      </div>
    </form>
  )
}
