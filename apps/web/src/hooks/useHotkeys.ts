import { useEffect, useLayoutEffect, useRef } from 'react'

type Bindings = Record<string, (e: KeyboardEvent) => void>

const typing = (el: EventTarget | null) => el instanceof HTMLElement && (el.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(el.tagName))

// useHotkeys binds "mod+k" style shortcuts; plain letters are ignored while the user is typing.
export function useHotkeys(bindings: Bindings) {
  const ref = useRef(bindings)
  useLayoutEffect(() => {
    ref.current = bindings
  })
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const mod = e.metaKey || e.ctrlKey
      const key = `${mod ? 'mod+' : ''}${e.key.toLowerCase()}`
      const run = ref.current[key]
      if (!run || (!mod && typing(e.target)) || e.altKey || document.querySelector('[aria-modal="true"]')) return
      e.preventDefault()
      run(e)
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [])
}
