import { useQueryClient } from '@tanstack/react-query'
import { ExternalLink, Loader2 } from 'lucide-react'
import { useEffect, useRef } from 'react'
import type { Output } from '@/api/client'
import { keys, useOutputLink } from '@/api/queries'
import { BrandTile } from '@/components/brand/Brand'
import { Button } from '@/components/ui/Button'
import { Dialog } from '@/components/ui/Dialog'
import { useToast } from '@/components/ui/toast-context'

// OutputLinkDialog waits for the owner to press Start in the bot chat; only that chat receives summaries.
export function OutputLinkDialog({ output, onClose }: { output: Output; onClose: () => void }) {
  const link = useOutputLink(output.id)
  const client = useQueryClient()
  const toast = useToast()
  const done = useRef(false)
  const status = link.data?.status

  useEffect(() => {
    if (status !== 'connected' || done.current) return
    done.current = true
    toast.show(`${output.name} is linked`)
    client.invalidateQueries({ queryKey: keys.outputs })
    onClose()
  }, [status, output.name, toast, client, onClose])

  return (
    <Dialog
      open
      onClose={onClose}
      title={`Link ${output.account}`}
      description="Summaries go only to the chat that presses Start."
      footer={<Button onClick={onClose}>Later</Button>}
    >
      <div className="flex flex-col items-center gap-4 py-2 text-center">
        <BrandTile brand="telegram" size={52} />
        {link.isError ? (
          <p className="max-w-sm text-[13.5px] text-accent-ink">{link.error.message}</p>
        ) : link.data?.url ? (
          <>
            <p className="max-w-sm text-[13.5px] leading-5 text-ink-3">
              Open the bot on the phone or computer where you want the summaries and press <b className="text-ink">Start</b>.
            </p>
            <a
              href={link.data.url}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-2 rounded-xl bg-ink px-4 py-2 text-[14px] font-medium text-canvas"
            >
              Open {output.account} <ExternalLink aria-hidden className="size-3.5" />
            </a>
            <p role="status" className="flex items-center gap-2 text-xs text-muted">
              <Loader2 aria-hidden className="size-3.5 animate-spin" />
              Waiting for Start…
            </p>
          </>
        ) : (
          <Loader2 aria-label="Loading" className="size-5 animate-spin text-muted" />
        )}
      </div>
    </Dialog>
  )
}
