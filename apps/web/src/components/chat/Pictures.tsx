import { X } from 'lucide-react'
import { useState } from 'react'
import type { ImageRef } from '@/api/types/chat'
import { Dialog } from '@/components/ui/Dialog'
import { imageUrl, type Picture } from '@/lib/pictures'

// ComposerPictures are the pictures waiting to go with the next message.
export function ComposerPictures({ pictures, onRemove }: { pictures: Picture[]; onRemove: (index: number) => void }) {
  if (pictures.length === 0) return null
  return (
    <div className="flex flex-wrap gap-2 px-3 pt-3">
      {pictures.map((p, i) => (
        <div key={p.url} className="group relative size-16 overflow-hidden rounded-xl border border-line-2 bg-well">
          <img src={p.url} alt={`Picture ${i + 1}`} className="size-full object-cover" />
          <button
            type="button"
            aria-label={`Remove picture ${i + 1}`}
            onClick={() => onRemove(i)}
            className="absolute top-1 right-1 flex size-5 items-center justify-center rounded-full bg-canvas/85 text-ink-2 opacity-0 group-focus-within:opacity-100 group-hover:opacity-100 hover:text-ink focus-visible:opacity-100"
          >
            <X aria-hidden className="size-3" strokeWidth={2.4} />
          </button>
        </div>
      ))}
    </div>
  )
}

// MessagePictures are the pictures the owner sent; each opens larger.
export function MessagePictures({ conversation, images }: { conversation: number; images: ImageRef[] }) {
  const [open, setOpen] = useState<number | null>(null)
  return (
    <div className="flex max-w-[80%] flex-wrap justify-end gap-2 self-end">
      {images.map((img, i) => (
        <button
          key={img.id}
          type="button"
          aria-label={`Open picture ${i + 1}`}
          onClick={() => setOpen(img.id)}
          className="overflow-hidden rounded-xl border border-line-2 bg-well hover:border-ink-3/60"
        >
          <img src={imageUrl(conversation, img.id)} alt={`Sent picture ${i + 1}`} loading="lazy" className="max-h-48 max-w-[240px] object-cover" />
        </button>
      ))}
      {open !== null && (
        <Dialog open onClose={() => setOpen(null)} title="Picture" size="xl">
          <img src={imageUrl(conversation, open)} alt="The picture, larger" className="mx-auto max-h-[75vh] rounded-xl object-contain" />
        </Dialog>
      )}
    </div>
  )
}
