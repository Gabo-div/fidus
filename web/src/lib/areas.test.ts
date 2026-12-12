import { describe, expect, it } from 'vitest'
import { AREA_COLORS, areaColor } from './areas'

describe('areaColor', () => {
  it('is stable for a name and ignores case and spaces', () => {
    expect(areaColor('trabajo')).toBe(areaColor(' Trabajo '))
  })

  it('spreads common names over different colors', () => {
    const names = ['personal', 'trabajo', 'universidad', 'cursos', 'familia', 'salud']
    expect(new Set(names.map(areaColor)).size).toBeGreaterThanOrEqual(4)
  })

  it('uses a neutral color when there is no area', () => {
    expect(areaColor('')).toBe(AREA_COLORS.neutral)
  })
})
