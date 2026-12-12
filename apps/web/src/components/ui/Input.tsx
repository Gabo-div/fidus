import { Eye, EyeOff } from 'lucide-react'
import { useState, type InputHTMLAttributes, type Ref, type TextareaHTMLAttributes } from 'react'
import { cn } from '@/lib/utils'

const field =
  'w-full rounded-xl border border-line-2 bg-[#121212] px-3.5 text-sm text-ink placeholder:text-faint transition-colors ' +
  'hover:border-[#383838] focus:border-ink-3 focus:outline-none focus-visible:outline-none focus:ring-3 focus:ring-white/8 ' +
  'aria-invalid:border-accent aria-invalid:ring-accent/15 disabled:opacity-50'

export function Input({ className, ref, ...props }: InputHTMLAttributes<HTMLInputElement> & { ref?: Ref<HTMLInputElement> }) {
  return <input ref={ref} className={cn(field, 'h-10.5', className)} {...props} />
}

export function Textarea({ className, ref, ...props }: TextareaHTMLAttributes<HTMLTextAreaElement> & { ref?: Ref<HTMLTextAreaElement> }) {
  return <textarea ref={ref} className={cn(field, 'min-h-20 py-3 leading-5', className)} {...props} />
}

// PasswordInput lets the owner check what they typed; the button never submits the form.
export function PasswordInput({ className, ref, ...props }: Omit<InputHTMLAttributes<HTMLInputElement>, 'type'> & { ref?: Ref<HTMLInputElement> }) {
  const [shown, setShown] = useState(false)
  const Icon = shown ? EyeOff : Eye
  return (
    <div className="relative">
      <Input ref={ref} type={shown ? 'text' : 'password'} className={cn('pr-11', className)} {...props} />
      <button
        type="button"
        aria-label={shown ? 'Hide password' : 'Show password'}
        aria-pressed={shown}
        onClick={() => setShown((v) => !v)}
        className="absolute inset-y-0 right-1 my-auto flex size-9 items-center justify-center rounded-lg text-muted hover:text-ink focus-visible:outline-2 focus-visible:outline-ink"
      >
        <Icon aria-hidden className="size-[17px]" />
      </button>
    </div>
  )
}
