import { CircleAlert, Check } from 'lucide-react'
import { createContext, useCallback, useContext, useMemo, useRef, useState, type ReactNode } from 'react'
import { cn } from '@/lib/utils'

type Toast = { id: number; text: string; tone: 'ok' | 'error'; action?: { label: string; run: () => void } }
type Api = { show: (text: string, opts?: { tone?: Toast['tone']; action?: Toast['action'] }) => void }

const ToastContext = createContext<Api>({ show: () => {} })

export function ToastProvider({ children }: { children: ReactNode }) {
  const [items, setItems] = useState<Toast[]>([])
  const next = useRef(0)
  const dismiss = useCallback((id: number) => setItems((all) => all.filter((t) => t.id !== id)), [])
  const show = useCallback<Api['show']>(
    (text, opts) => {
      const id = ++next.current
      setItems((all) => [...all.slice(-2), { id, text, tone: opts?.tone ?? 'ok', action: opts?.action }])
      window.setTimeout(() => dismiss(id), opts?.action ? 7000 : 4500)
    },
    [dismiss],
  )
  const value = useMemo(() => ({ show }), [show])
  return (
    <ToastContext.Provider value={value}>
      {children}
      <div role="status" aria-live="polite" className="pointer-events-none fixed right-4 bottom-4 z-[60] flex w-[min(380px,calc(100%-32px))] flex-col gap-2">
        {items.map((t) => (
          <div
            key={t.id}
            className={cn(
              'pointer-events-auto flex items-center gap-2.5 rounded-2xl border px-3.5 py-2.5 text-[13.5px] shadow-[0_16px_40px_rgba(0,0,0,0.5)] animate-[rise_160ms_ease-out]',
              t.tone === 'error' ? 'border-accent/35 bg-[#2A1818] text-accent-ink' : 'border-line-2 bg-card text-ink',
            )}
          >
            {t.tone === 'error' ? <CircleAlert aria-hidden className="size-4 shrink-0" /> : <Check aria-hidden className="size-4 shrink-0" />}
            <span className="flex-1">{t.text}</span>
            {t.action && (
              <button
                type="button"
                className="rounded-lg bg-hover px-2.5 py-1 text-xs font-medium text-ink"
                onClick={() => {
                  t.action!.run()
                  dismiss(t.id)
                }}
              >
                {t.action.label}
              </button>
            )}
          </div>
        ))}
      </div>
    </ToastContext.Provider>
  )
}

export const useToast = () => useContext(ToastContext)
