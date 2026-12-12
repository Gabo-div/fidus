// Logo is "Orbit": a ring with a red dot riding on it; the cut-out around the dot takes the tile color.
export function LogoMark({ size = 20, ink = '#111111', tile = '#F2F2F2', title }: { size?: number; ink?: string; tile?: string; title?: string }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" role={title ? 'img' : undefined} aria-label={title} aria-hidden={title ? undefined : true}>
      <circle cx="11" cy="13" r="7" fill="none" stroke={ink} strokeWidth="2.6" />
      <circle cx="17.2" cy="6.8" r="3.9" fill={tile} />
      <circle cx="17.2" cy="6.8" r="2.5" fill="#E5383B" />
    </svg>
  )
}

export function Logo({ size = 32, title = 'Fidus' }: { size?: number; title?: string }) {
  return (
    <span className="flex shrink-0 items-center justify-center bg-ink" style={{ width: size, height: size, borderRadius: size * 0.31 }}>
      <LogoMark size={Math.round(size * 0.66)} title={title} />
    </span>
  )
}
