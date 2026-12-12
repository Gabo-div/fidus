import type { ButtonHTMLAttributes, Ref } from 'react'
import { cn } from '@/lib/utils'

const variants = {
  primary: 'bg-ink text-canvas font-semibold hover:bg-white',
  secondary: 'bg-hover text-ink hover:bg-[#2E2E2E]',
  ghost: 'bg-transparent text-ink-3 hover:bg-hover hover:text-ink',
  danger: 'bg-transparent text-accent-ink border border-accent/40 hover:bg-accent-soft',
  accent: 'bg-accent text-white font-semibold hover:bg-[#F04548]',
}

const sizes = {
  sm: 'h-8 px-3 text-[12.5px] gap-1.5',
  md: 'h-10 px-4 text-sm gap-2',
  lg: 'h-11 px-5 text-[15px] gap-2',
  icon: 'size-9 justify-center rounded-[10px]',
  'icon-sm': 'size-8 justify-center rounded-[9px]',
}

export type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: keyof typeof variants
  size?: keyof typeof sizes
  ref?: Ref<HTMLButtonElement>
}

export function Button({ variant = 'secondary', size = 'md', className, type = 'button', ...props }: ButtonProps) {
  return (
    <button
      type={type}
      className={cn(
        'inline-flex shrink-0 items-center rounded-full font-medium whitespace-nowrap transition-colors select-none',
        'disabled:pointer-events-none disabled:opacity-45 [&_svg]:shrink-0',
        variants[variant],
        sizes[size],
        className,
      )}
      {...props}
    />
  )
}
