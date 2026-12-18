import { Volume2, VolumeX } from 'lucide-react'
import { useStoredState } from '@/hooks/useStoredState'
import { SOUND_KEY } from '@/lib/sound'

export function AlertSound() {
  const [on, setOn] = useStoredState(SOUND_KEY, true)
  const label = on ? 'Mute alert sound' : 'Play alert sound'
  const Icon = on ? Volume2 : VolumeX
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      aria-pressed={on}
      onClick={() => setOn(!on)}
      className="flex size-8 items-center justify-center rounded-[9px] bg-[#242424] text-ink-2 hover:text-ink"
    >
      <Icon aria-hidden className="size-[15px]" />
    </button>
  )
}
