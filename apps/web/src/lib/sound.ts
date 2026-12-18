export const SOUND_KEY = 'fidus.sound'

export function soundOn() {
  try {
    return window.localStorage.getItem(SOUND_KEY) !== 'false'
  } catch {
    return true
  }
}
