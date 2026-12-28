import { useEffect, useRef } from 'react'
import { Button } from '@/components/ui/Button'
import { Snippet } from '@/components/ui/Snippet'

type Props = { name: string; secret: string; onDone: () => void }

// SecretStep shows a new key, the only time it can be. The caller's dialog must have no other way out.
export function SecretStep({ name, secret, onDone }: Props) {
  const root = useRef<HTMLDivElement>(null)

  useEffect(() => root.current?.querySelector('textarea')?.focus(), [])

  return (
    <div ref={root} className="flex flex-col gap-[18px]">
      <p className="text-sm leading-5 break-words text-ink-2">
        Give this key to {name}. It will not be shown again. If you lose it, issue a new one from the integration.
      </p>
      <Snippet id="integration-key" label="Key" text={secret} rows={2} />
      <div className="flex justify-end">
        <Button variant="primary" onClick={onDone}>
          Done
        </Button>
      </div>
    </div>
  )
}
