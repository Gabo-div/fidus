import { useEffect, useState } from 'react'

// useNow is the current time, refreshed every `ms` while `active`.
export function useNow(ms: number, active = true) {
  const [now, setNow] = useState(() => new Date())
  useEffect(() => {
    if (!active) return
    const timer = setInterval(() => setNow(new Date()), ms)
    return () => clearInterval(timer)
  }, [ms, active])
  return now
}
