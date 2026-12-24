import { useRef, useState } from 'react'
import { ApiError } from '@/api/client'

type State = { open: boolean; codeError?: string; error?: string }

// unsure says a request that carried a code may have been done all the same: no answer, or a failing server.
export const unsure = (error: Error | null, code: string | undefined) => !!code && !!error && !(error instanceof ApiError && error.status < 500)

// useWithCode sends a request as it is, and asks for an authenticator code only when the server does.
export function useWithCode<Body extends object, R>(run: (body: Body & { code?: string }) => Promise<R>) {
  const [state, setState] = useState<State>({ open: false })
  const [pending, setPending] = useState(false)
  // The request waiting for a code, and whether one is on its way, read before React renders again.
  const held = useRef<Body | null>(null)
  const busy = useRef(false)

  async function attempt(body: Body, code?: string) {
    if (busy.current) return
    busy.current = true
    held.current = body
    setPending(true)
    setState((s) => ({ open: s.open }))
    let next: State = { open: false }
    try {
      await run((code === undefined ? body : { ...body, code }) as Body & { code?: string })
    } catch (e) {
      const refused = e instanceof ApiError ? e : null
      const message = refused?.message ?? 'Could not reach the server.'
      if (refused?.codeRequired && code === undefined) next = { open: true }
      else if (code !== undefined && (refused?.codeRequired || refused?.status === 429)) next = { open: true, codeError: message }
      else next = { open: false, error: message }
    }
    busy.current = false
    setPending(false)
    // Dropped while it was on its way.
    if (held.current !== body) return
    setState(next)
    // Nothing asks for it again, and it may hold a secret.
    if (!next.open) held.current = null
  }

  return {
    send: (body: Body) => void attempt(body),
    code: {
      open: state.open,
      error: state.codeError,
      submit: (code: string) => {
        if (held.current) void attempt(held.current, code)
      },
      cancel: () => {
        held.current = null
        setState({ open: false })
      },
    },
    pending,
    error: state.error,
  }
}
