import { useEffect, useState } from 'react'

// useStoredState remembers a small UI preference per browser; storage can be blocked, so it never throws.
export function useStoredState<T>(key: string, initial: T) {
  const [value, setValue] = useState<T>(() => {
    try {
      const raw = window.localStorage.getItem(key)
      return raw === null ? initial : (JSON.parse(raw) as T)
    } catch {
      return initial
    }
  })
  useEffect(() => {
    try {
      window.localStorage.setItem(key, JSON.stringify(value))
    } catch {
      // Private windows or blocked storage: the preference just won't persist.
    }
  }, [key, value])
  return [value, setValue] as const
}
