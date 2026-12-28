import { Copy } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { Field } from '@/components/ui/Field'
import { useToast } from '@/components/ui/toast-context'

export function CopyButton({ text, what }: { text: string; what: string }) {
  const toast = useToast()
  return (
    <Button
      size="icon-sm"
      variant="ghost"
      aria-label={`Copy ${what}`}
      onClick={() =>
        navigator.clipboard.writeText(text).then(
          () => toast.show(`${what} copied`),
          () => toast.show('Could not copy. Select the text and copy it.', { tone: 'error' }),
        )
      }
    >
      <Copy aria-hidden className="size-3.5" />
    </Button>
  )
}

// Snippet is text to copy elsewhere, such as a secret or a command; focusing it selects it all.
export function Snippet({ id, label, text, rows = 1 }: { id: string; label: string; text: string; rows?: number }) {
  return (
    <Field id={id} label={label}>
      <div className="flex items-start gap-2">
        <textarea
          id={id}
          readOnly
          rows={rows}
          value={text}
          onFocus={(e) => e.currentTarget.select()}
          className="min-w-0 flex-1 resize-none rounded-xl border border-line-2 bg-surface px-3 py-2 font-mono text-[12px] leading-4 text-ink-3"
        />
        <CopyButton text={text} what={label} />
      </div>
    </Field>
  )
}
