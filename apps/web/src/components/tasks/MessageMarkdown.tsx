import type { ReactNode } from 'react'
import Markdown, { type Components } from 'react-markdown'
import remarkBreaks from 'remark-breaks'
import remarkGfm from 'remark-gfm'
import { safeUrl } from '@/lib/safeUrl'

const link = 'text-ink underline underline-offset-2 [overflow-wrap:anywhere] hover:text-ink-2'

function ExternalLink({ href, children }: { href?: string; children?: ReactNode }) {
  return href ? (
    <a href={href} target="_blank" rel="noopener noreferrer" className={link}>
      {children}
    </a>
  ) : (
    <span>{children}</span>
  )
}

const components: Components = {
  a: ({ href, children }) => <ExternalLink href={href}>{children}</ExternalLink>,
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

// Cite is what a ref such as [m12] in an agent's reply points to: a card on the same page.
export type Cite = { anchor: string; text: string; label: string }

const CITE = /(\s?)\[([mt]\d+)\]/g

// MessageMarkdown shows text someone else wrote: raw HTML is dropped, nothing is loaded, and links open outside.
// With cites, each known ref becomes a link to its card and an unknown one is dropped.
export function MessageMarkdown({ text, cites }: { text: string; cites?: Map<string, Cite> }) {
  if (!cites) {
    return (
      <Markdown skipHtml remarkPlugins={[remarkGfm, remarkBreaks]} urlTransform={safeUrl} components={components}>
        {text}
      </Markdown>
    )
  }
  const anchors = new Map([...cites.values()].map((c) => [`#${c.anchor}`, c]))
  const linked = text.replace(CITE, (_, space: string, ref: string) => {
    const c = cites.get(ref)
    return c ? `${space}[${c.text}](#${c.anchor})` : ''
  })
  return (
    <Markdown
      skipHtml
      remarkPlugins={[remarkGfm, remarkBreaks]}
      urlTransform={(url) => (anchors.has(url) ? url : safeUrl(url))}
      components={{
        ...components,
        a: ({ href, children }) => {
          const c = href ? anchors.get(href) : undefined
          return c ? (
            <a
              href={href}
              aria-label={c.label}
              className="mx-0.5 inline-flex h-[18px] min-w-[18px] items-center justify-center rounded-md bg-accent-soft px-1 align-[1px] text-[11px] font-semibold text-accent-ink no-underline hover:bg-accent/25"
            >
              {c.text}
            </a>
          ) : (
            <ExternalLink href={href}>{children}</ExternalLink>
          )
        },
      }}
    >
      {linked}
    </Markdown>
  )
}
