import { useRef, type ClipboardEvent, type KeyboardEvent } from 'react'
import { cn } from '@/lib/utils'

type Props = { value: string; onChange: (value: string) => void; length?: number; invalid?: boolean; disabled?: boolean }

// OtpInput shows one box per digit but behaves as a single code: typing advances, Backspace goes back and a pasted code fills every box.
export function OtpInput({ value, onChange, length = 6, invalid, disabled }: Props) {
  const refs = useRef<(HTMLInputElement | null)[]>([])
  const digits = Array.from({ length }, (_, i) => value[i] ?? '')
  const focus = (i: number) => refs.current[Math.max(0, Math.min(length - 1, i))]?.focus()

  function setFrom(index: number, typed: string) {
    const clean = typed.replace(/\D/g, '')
    if (!clean) return
    const next = (value.slice(0, index) + clean).slice(0, length)
    onChange(next)
    focus(next.length)
  }

  function onKeyDown(index: number, event: KeyboardEvent<HTMLInputElement>) {
    if (event.key === 'Backspace') {
      event.preventDefault()
      if (digits[index]) onChange(value.slice(0, index))
      else focus(index - 1)
    } else if (event.key === 'ArrowLeft') {
      event.preventDefault()
      focus(index - 1)
    } else if (event.key === 'ArrowRight') {
      event.preventDefault()
      focus(index + 1)
    }
  }

  function onPaste(index: number, event: ClipboardEvent<HTMLInputElement>) {
    event.preventDefault()
    setFrom(index, event.clipboardData.getData('text'))
  }

  const half = Math.floor(length / 2)
  return (
    <div className="flex items-center justify-between gap-2">
      {digits.map((digit, i) => (
        <span key={i} className="contents">
          {i === half && <span aria-hidden className="h-0.5 w-2.5 shrink-0 rounded-full bg-[#3A3A3A]" />}
          <input
            ref={(el) => {
              refs.current[i] = el
            }}
            aria-label={`Digit ${i + 1}`}
            aria-invalid={invalid || undefined}
            inputMode="numeric"
            autoComplete={i === 0 ? 'one-time-code' : 'off'}
            maxLength={length}
            disabled={disabled}
            value={digit}
            onChange={(e) => setFrom(i, e.target.value.slice(digit ? 1 : 0) || e.target.value)}
            onKeyDown={(e) => onKeyDown(i, e)}
            onPaste={(e) => onPaste(i, e)}
            onFocus={(e) => e.target.select()}
            className={cn(
              'h-[54px] w-11 min-w-0 rounded-xl border border-line-2 bg-[#121212] text-center font-mono text-[22px] font-medium text-ink',
              'focus:border-ink focus:outline-none focus:ring-4 focus:ring-white/8 aria-invalid:border-accent',
            )}
          />
        </span>
      ))}
    </div>
  )
}
