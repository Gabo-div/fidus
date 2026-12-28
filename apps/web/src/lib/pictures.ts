export const MAX_PICTURES = 4

const TYPES = ['image/png', 'image/jpeg', 'image/gif', 'image/webp']
// Smaller files go as they are; bigger ones are scaled to the longest side vision models read at full detail.
const KEEP_BYTES = 1_500_000
const MAX_SIDE = 1568

export type Picture = { url: string; data: string }

export class PictureError extends Error {}

const fromDataUrl = (url: string): Picture => ({ url, data: url.slice(url.indexOf(',') + 1) })

function dataUrl(file: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result))
    reader.onerror = () => reject(reader.error)
    reader.readAsDataURL(file)
  })
}

export async function readPicture(file: File): Promise<Picture> {
  if (!TYPES.includes(file.type)) throw new PictureError('Only PNG, JPEG, GIF or WebP pictures can be attached.')
  if (file.size <= KEEP_BYTES) return fromDataUrl(await dataUrl(file))
  const bitmap = await createImageBitmap(file)
  const scale = Math.min(1, MAX_SIDE / Math.max(bitmap.width, bitmap.height))
  const canvas = document.createElement('canvas')
  canvas.width = Math.round(bitmap.width * scale)
  canvas.height = Math.round(bitmap.height * scale)
  canvas.getContext('2d')?.drawImage(bitmap, 0, 0, canvas.width, canvas.height)
  bitmap.close()
  const webp = canvas.toDataURL('image/webp', 0.85)
  return fromDataUrl(webp.startsWith('data:image/webp') ? webp : canvas.toDataURL('image/jpeg', 0.85))
}

export const imageUrl = (conversation: number, id: number) => `/api/chats/${conversation}/images/${id}`
