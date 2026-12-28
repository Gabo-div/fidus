import { useQueryClient } from '@tanstack/react-query'
import { Loader2, QrCode, Smartphone } from 'lucide-react'
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { ApiError, type Source } from '@/api/client'
import { keys, useConnectSource, useLinkStatus, useLinkWithQR, useSubmitLink } from '@/api/queries'
import type { LinkStatus } from '@/api/types/api'
import { BrandTile } from '@/components/brand/Brand'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { Field } from '@/components/ui/Field'
import { Input } from '@/components/ui/Input'
import { useToast } from '@/components/ui/toast-context'

const NOT_SET_UP: Partial<Record<Source['kind'], string>> = {
  telegram: 'Telegram sign-in is not set up. Add TELEGRAM_APP_ID and TELEGRAM_APP_HASH (from my.telegram.org) to .env and restart Fidus.',
  whatsapp: 'WhatsApp is not available on this server.',
}

type Props = { source: Source; onClose: () => void }

// LinkDialog links a WhatsApp source by QR code or signs a Telegram source in; Gmail goes through Google instead.
export function LinkDialog({ source, onClose }: Props) {
  const connect = useConnectSource()
  const client = useQueryClient()
  const toast = useToast()
  const [step, setStep] = useState<string | null>(null)
  const [attempt, setAttempt] = useState(0)
  const sent = useRef(false)
  const finished = useRef(false)

  function start() {
    connect.mutate(source.id, {
      onSuccess: (r) => {
        setStep(r.step ?? null)
        setAttempt((n) => n + 1)
        client.resetQueries({ queryKey: keys.link(source.id) })
      },
      onError: (e) => {
        toast.show(
          e instanceof ApiError && e.status === 503
            ? (NOT_SET_UP[source.kind] ?? e.message)
            : e instanceof ApiError
              ? e.message
              : 'Could not start the connection.',
          { tone: 'error' },
        )
        onClose()
      },
    })
  }

  useEffect(() => {
    if (sent.current) return
    sent.current = true
    start()
  })

  function done() {
    if (finished.current) return
    finished.current = true
    toast.show(`${source.name} is connected`)
    client.invalidateQueries({ queryKey: keys.sources })
    onClose()
  }

  return source.kind === 'whatsapp' ? (
    <WhatsAppLink source={source} started={step !== null} onRetry={start} retrying={connect.isPending} onDone={done} onClose={onClose} />
  ) : (
    <TelegramSignIn source={source} step={step} attempt={attempt} onRestart={start} onDone={done} onClose={onClose} />
  )
}

function WhatsAppLink({
  source,
  started,
  onRetry,
  retrying,
  onDone,
  onClose,
}: {
  source: Source
  started: boolean
  onRetry: () => void
  retrying: boolean
  onDone: () => void
  onClose: () => void
}) {
  const status = useLinkStatus(source.id, started)
  const step = status.data?.step
  useEffect(() => {
    if (step === 'connected') onDone()
  }, [step, onDone])

  const ended = step === 'expired' || step === 'failed'
  return (
    <Dialog
      open
      onClose={onClose}
      title="Link WhatsApp"
      description="Fidus joins as one more linked device. It only reads; only an integration you create can send, within what you allow."
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          {ended && (
            <Button variant="primary" disabled={retrying} onClick={onRetry}>
              New code
            </Button>
          )}
        </>
      }
    >
      <div className="flex flex-col items-center gap-4 py-2 text-center">
        {status.data?.qr ? (
          <img src={status.data.qr} alt="WhatsApp QR code" width={240} height={240} className="rounded-xl bg-white p-3" />
        ) : ended ? (
          <div className="flex size-[240px] flex-col items-center justify-center gap-2 rounded-xl border border-line-2 px-6 text-[13.5px] text-ink-3">
            <BrandTile brand="whatsapp" size={44} />
            <p>{step === 'expired' ? 'The code expired before it was scanned.' : status.data?.message || 'Linking failed.'}</p>
          </div>
        ) : (
          <div className="flex size-[240px] items-center justify-center rounded-xl border border-line-2" role="status" aria-label="Preparing the code">
            <Loader2 aria-hidden className="size-6 animate-spin text-muted" />
          </div>
        )}
        <ol className="flex max-w-sm list-decimal flex-col gap-1 pl-5 text-left text-[13px] leading-5 text-ink-3">
          <li>Open WhatsApp on your phone.</li>
          <li>Go to Settings › Linked devices › Link a device.</li>
          <li>Point the camera at this code.</li>
        </ol>
        <p className="flex items-center gap-1.5 text-xs text-muted">
          <Smartphone aria-hidden className="size-3.5" />
          Only messages from now on are read.
        </p>
      </div>
    </Dialog>
  )
}

const FIELDS: Record<string, { label: string; button: string; type: string; autoComplete: string; inputMode?: 'tel' | 'numeric'; placeholder?: string }> = {
  phone: { label: 'Phone number', button: 'Send code', type: 'tel', autoComplete: 'tel', inputMode: 'tel', placeholder: '+5491100000000' },
  code: { label: 'Code', button: 'Continue', type: 'text', autoComplete: 'one-time-code', inputMode: 'numeric' },
  password: { label: 'Two-step password', button: 'Continue', type: 'password', autoComplete: 'current-password' },
}

function TelegramSignIn({
  source,
  step,
  attempt,
  onRestart,
  onDone,
  onClose,
}: {
  source: Source
  step: string | null
  attempt: number
  onRestart: () => void
  onDone: () => void
  onClose: () => void
}) {
  const submit = useSubmitLink()
  const qr = useLinkWithQR()
  const [current, setCurrent] = useState(step)
  const [hint, setHint] = useState('')
  const [value, setValue] = useState('')
  const [error, setError] = useState('')
  const [lost, setLost] = useState(false)
  const [image, setImage] = useState('')
  // A new attempt or step from the server starts the form over, during render rather than in an effect.
  const [shown, setShown] = useState({ step, attempt })
  if (shown.step !== step || shown.attempt !== attempt) {
    setShown({ step, attempt })
    setCurrent(step)
    setHint('')
    setValue('')
    setLost(false)
    setError('')
    setImage('')
  }

  // While a QR code is shown the status is polled: it brings fresh codes, then the password step or how it ended.
  const status = useLinkStatus(source.id, current === 'qr' && !lost)
  const polled = status.data
  const [seen, setSeen] = useState<LinkStatus | undefined>(undefined)
  if (current === 'qr' && polled && polled !== seen) {
    setSeen(polled)
    if (polled.step === 'password') {
      setCurrent('password')
      setHint(polled.hint ?? '')
    } else if (polled.step === 'failed' || polled.step === 'idle') {
      setLost(true)
      setError(polled.message || 'Sign-in failed.')
    }
  }
  const connected = current === 'qr' && polled?.step === 'connected'
  useEffect(() => {
    if (connected) onDone()
  }, [connected, onDone])

  function scanInstead() {
    setError('')
    qr.mutate(source.id, {
      onSuccess: (r) => {
        if (r.step === 'connected') return onDone()
        if (r.step === 'failed') {
          setLost(true)
          setError(r.message || 'Sign-in failed.')
          return
        }
        setImage(r.qr ?? '')
        setValue('')
        setCurrent(r.step)
        setHint(r.hint ?? '')
      },
      onError: (err) => {
        setError(err instanceof ApiError ? err.message : 'Telegram did not answer; try again.')
        if (err instanceof ApiError && (err.status === 409 || err.step === 'failed')) setLost(true)
      },
    })
  }

  function send(e: FormEvent) {
    e.preventDefault()
    if (!value.trim()) return
    submit.mutate(
      { id: source.id, value: value.trim() },
      {
        onSuccess: (r) => {
          setError('')
          if (r.step === 'connected') return onDone()
          if (r.step === 'failed') {
            setLost(true)
            setError(r.message || 'Sign-in failed.')
            return
          }
          if (r.step !== current) setValue('')
          setCurrent(r.step)
          setHint(r.hint ?? '')
        },
        onError: (err) => {
          setError(err instanceof ApiError ? err.message : 'Telegram did not answer; try again.')
          if (!(err instanceof ApiError)) return
          if (err.status === 409 || err.step === 'failed') return setLost(true)
          if (err.step && err.step !== current) {
            setValue('')
            setCurrent(err.step)
          }
        },
      },
    )
  }

  const field = current ? FIELDS[current] : undefined
  const code = polled?.step === 'qr' && polled.qr ? polled.qr : image
  const canScan = !lost && (current === 'phone' || current === 'code')
  return (
    <Dialog
      open
      onClose={onClose}
      title="Sign in to Telegram"
      description="Fidus signs in as one more session. It only reads; only an integration you create can send, within what you allow."
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          {lost ? (
            <Button variant="primary" onClick={onRestart}>
              Start again
            </Button>
          ) : (
            field && (
              <Button variant="primary" type="submit" form="telegram-sign-in" disabled={submit.isPending || !value.trim()}>
                {field.button}
              </Button>
            )
          )}
        </>
      }
    >
      <form id="telegram-sign-in" onSubmit={send} className="flex flex-col gap-4">
        <div className="flex items-center gap-3">
          <BrandTile brand="telegram" size={40} />
          <p className="text-[13px] leading-5 text-ink-3">
            {current === 'code'
              ? hint || 'Telegram sent a code to your other sessions or by SMS.'
              : current === 'password'
                ? 'This account has two-step verification.'
                : current === 'qr'
                  ? 'Scan this code from a Telegram app where you are signed in.'
                  : 'Use the number of the account Fidus should read.'}
          </p>
        </div>
        {field && !lost ? (
          <Field id="tg-value" label={field.label} hint={current === 'password' && hint ? `Hint: ${hint}` : undefined} error={error || undefined}>
            <Input
              key={current}
              id="tg-value"
              data-autofocus
              type={field.type}
              inputMode={field.inputMode}
              autoComplete={field.autoComplete}
              placeholder={field.placeholder}
              maxLength={256}
              value={value}
              aria-invalid={error ? true : undefined}
              aria-describedby={error ? 'tg-value-error' : undefined}
              onChange={(e) => {
                setValue(e.target.value)
                setError('')
              }}
            />
          </Field>
        ) : current === 'qr' && !lost ? (
          <div className="flex flex-col items-center gap-4 text-center">
            {code ? (
              <img src={code} alt="Telegram QR code" width={240} height={240} className="rounded-xl bg-white p-3" />
            ) : (
              <div className="flex size-[240px] items-center justify-center rounded-xl border border-line-2" role="status" aria-label="Preparing the code">
                <Loader2 aria-hidden className="size-6 animate-spin text-muted" />
              </div>
            )}
            <ol className="flex max-w-sm list-decimal flex-col gap-1 pl-5 text-left text-[13px] leading-5 text-ink-3">
              <li>Open Telegram on your phone.</li>
              <li>Go to Settings › Devices › Link Desktop Device.</li>
              <li>Point the camera at this code.</li>
            </ol>
          </div>
        ) : lost ? null : (
          <div role="status" aria-label="Connecting to Telegram" className="flex justify-center py-4">
            <Loader2 aria-hidden className="size-5 animate-spin text-muted" />
          </div>
        )}
        {canScan && (
          <Button variant="ghost" size="sm" className="self-start" disabled={qr.isPending || submit.isPending} onClick={scanInstead}>
            <QrCode aria-hidden className="size-3.5" />
            Use a QR code instead
          </Button>
        )}
        {(lost || current === 'qr') && error && <p className="text-[12.5px] text-accent-ink">{error}</p>}
      </form>
    </Dialog>
  )
}
