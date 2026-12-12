import type { InputHTMLAttributes, Ref, TextareaHTMLAttributes } from 'react'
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
