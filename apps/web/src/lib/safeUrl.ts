// Only links that leave Fidus for the web or mail; a relative or script link from a message gets no href.
export function safeUrl(url: string) {
  try {
    const u = new URL(url)
    return u.protocol === 'https:' || u.protocol === 'http:' || u.protocol === 'mailto:' ? url : ''
  } catch {
    return ''
  }
}
