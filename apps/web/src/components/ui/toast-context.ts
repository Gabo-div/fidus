import { createContext, useContext } from 'react'

export type Toast = { id: number; text: string; tone: 'ok' | 'error'; action?: { label: string; run: () => void } }
export type Api = { show: (text: string, opts?: { tone?: Toast['tone']; action?: Toast['action'] }) => void }

export const ToastContext = createContext<Api>({ show: () => {} })

export const useToast = () => useContext(ToastContext)
