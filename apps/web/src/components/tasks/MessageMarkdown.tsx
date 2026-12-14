import Markdown, { type Components } from 'react-markdown'
import remarkBreaks from 'remark-breaks'
import remarkGfm from 'remark-gfm'

// Only links that leave Fidus for the web or mail; a relative or script link from a message gets no href.
function safeUrl(url: string) {
  try {
    const u = new URL(url)
    return u.protocol === 'https:' || u.protocol === 'http:' || u.protocol === 'mailto:' ? url : ''
  } catch {
    return ''
  }
}

const link = 'text-ink underline underline-offset-2 [overflow-wrap:anywhere] hover:text-ink-2'

const components: Components = {
  a: ({ href, children }) =>
    href ? (
      <a href={href} target="_blank" rel="noopener noreferrer" className={link}>
        {children}
      </a>
    ) : (
      <span>{children}</span>
    ),
  // A picture from a message is never loaded: it may be a tracking pixel. It stays a link the owner can open.
  img: ({ src, alt }) =>
    typeof src === 'string' && src ? (
      <a href={src} target="_blank" rel="noopener noreferrer" className={link}>
        {alt || 'Image'}
      </a>
    ) : null,
  p: ({ children }) => <p className="my-1 first:mt-0 last:mb-0">{children}</p>,
  h1: ({ children }) => <p className="my-1.5 font-semibold text-ink">{children}</p>,
  h2: ({ children }) => <p className="my-1.5 font-semibold text-ink">{children}</p>,
  h3: ({ children }) => <p className="my-1.5 font-semibold text-ink">{children}</p>,
  h4: ({ children }) => <p className="my-1 font-semibold">{children}</p>,
  h5: ({ children }) => <p className="my-1 font-semibold">{children}</p>,
  h6: ({ children }) => <p className="my-1 font-semibold">{children}</p>,
  strong: ({ children }) => <strong className="font-semibold text-ink">{children}</strong>,
  ul: ({ children }) => <ul className="my-1 list-disc pl-5">{children}</ul>,
  ol: ({ children }) => <ol className="my-1 list-decimal pl-5">{children}</ol>,
  blockquote: ({ children }) => <blockquote className="my-1 border-l-2 border-line-2 pl-3 text-muted">{children}</blockquote>,
  code: ({ children }) => <code className="rounded bg-well px-1 font-mono text-[12.5px]">{children}</code>,
  pre: ({ children }) => <pre className="my-1.5 overflow-x-auto rounded-lg bg-well p-2.5 [&>code]:bg-transparent [&>code]:p-0">{children}</pre>,
  table: ({ children }) => (
    <div className="my-1.5 overflow-x-auto">
      <table className="text-[12.5px] [&_td]:border [&_td]:border-line-2 [&_td]:px-2 [&_td]:py-1 [&_th]:border [&_th]:border-line-2 [&_th]:px-2 [&_th]:py-1">
        {children}
      </table>
    </div>
  ),
  hr: () => <hr className="my-2 border-line-2" />,
}

// MessageMarkdown shows text someone else wrote: raw HTML is dropped, nothing is loaded, and links open outside.
export function MessageMarkdown({ text }: { text: string }) {
  return (
    <Markdown skipHtml remarkPlugins={[remarkGfm, remarkBreaks]} urlTransform={safeUrl} components={components}>
      {text}
    </Markdown>
  )
}
