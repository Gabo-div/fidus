export type AreaColor = { bg: string; fg: string }

export const AREA_COLORS = {
  neutral: { bg: '#2C2C2C', fg: '#D6D6D6' },
  palette: [
    { bg: '#3F2F5A', fg: '#DCCBF7' },
    { bg: '#1D4545', fg: '#B5E6DF' },
    { bg: '#22406A', fg: '#D3E5FB' },
    { bg: '#5C4A1A', fg: '#F6E4B4' },
    { bg: '#5A2A44', fg: '#F7CFE2' },
    { bg: '#24503A', fg: '#D2F0DD' },
    { bg: '#5A3A22', fg: '#F5D8C2' },
  ] as AreaColor[],
}

export function areaColor(area: string): AreaColor {
  const key = area.trim().toLowerCase()
  if (!key) return AREA_COLORS.neutral
  let hash = 0
  for (const ch of key) hash = (hash * 31 + ch.codePointAt(0)!) >>> 0
  return AREA_COLORS.palette[hash % AREA_COLORS.palette.length]
}
