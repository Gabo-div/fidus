import type { CSSProperties } from 'react'

const GAP = 6
const MAX_HEIGHT = 288

// place puts a popup list under its anchor, or above it when there is more room there. It is fixed to the viewport
// so a scrolling parent, like a dialog's body, never clips it.
export function place(anchor: HTMLElement): CSSProperties {
  const r = anchor.getBoundingClientRect()
  const below = window.innerHeight - r.bottom - GAP * 2
  const above = r.top - GAP * 2
  const up = below < Math.min(MAX_HEIGHT, 160) && above > below
  return {
    position: 'fixed',
    left: r.left,
    width: Math.max(r.width, 192),
    maxHeight: Math.min(MAX_HEIGHT, up ? above : below),
    ...(up ? { bottom: window.innerHeight - r.top + GAP } : { top: r.bottom + GAP }),
  }
}
