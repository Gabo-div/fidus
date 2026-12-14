import { Bell } from 'lucide-react'
import { useState } from 'react'

// DesktopAlerts asks once for permission to notify; the browser remembers the answer, so it hides after it.
export function DesktopAlerts() {
  const [permission, setPermission] = useState(() => (typeof Notification === 'undefined' ? 'unsupported' : Notification.permission))
  if (permission !== 'default') return null
  return (
    <button
      type="button"
      aria-label="Turn on desktop alerts"
      title="Turn on desktop alerts"
      onClick={async () => setPermission(await Notification.requestPermission())}
      className="flex size-8 items-center justify-center rounded-[9px] bg-[#242424] text-ink-2 hover:text-ink"
    >
      <Bell aria-hidden className="size-[15px]" />
    </button>
  )
}
