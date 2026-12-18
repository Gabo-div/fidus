let ctx: AudioContext | null = null

function context() {
  if (typeof AudioContext === 'undefined') return null
  ctx ??= new AudioContext()
  return ctx
}

// Browsers keep audio suspended until the person interacts with the page, so the first click or key unlocks it.
if (typeof window !== 'undefined') {
  const unlock = () =>
    void context()
      ?.resume()
      .catch(() => {})
  window.addEventListener('pointerdown', unlock, { once: true })
  window.addEventListener('keydown', unlock, { once: true })
}

export function chime() {
  const audio = context()
  if (!audio) return
  void audio.resume().catch(() => {})
  const start = audio.currentTime
  ;[880, 1320].forEach((freq, i) => {
    const at = start + i * 0.12
    const osc = audio.createOscillator()
    const gain = audio.createGain()
    osc.type = 'sine'
    osc.frequency.value = freq
    gain.gain.setValueAtTime(0.0001, at)
    gain.gain.exponentialRampToValueAtTime(0.18, at + 0.015)
    gain.gain.exponentialRampToValueAtTime(0.0001, at + 0.35)
    osc.connect(gain).connect(audio.destination)
    osc.start(at)
    osc.stop(at + 0.4)
  })
}
