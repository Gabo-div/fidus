import { TriangleAlert } from 'lucide-react'

export function FullAccessWarning() {
  return (
    <p className="flex items-start gap-2 rounded-xl border border-accent/35 bg-accent/8 px-3 py-2.5 text-[13px] leading-[18px] text-accent-ink">
      <TriangleAlert aria-hidden className="mt-px size-[15px] shrink-0" />
      This program will read and answer in every chat of this account, new ones included. Only do this for a program you run yourself.
    </p>
  )
}
