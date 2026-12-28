import { siBitbucket, siClaude, siDiscord, siGithub, siGmail, siJira, siOllama, siOpenrouter, siTelegram, siWhatsapp } from 'simple-icons'
import { Bot, Rss } from 'lucide-react'
import type { Source } from '@/api/client'
import type { AgentBrand } from '@/lib/agents'
import { cn } from '@/lib/utils'

export type Brand = Source['kind'] | AgentBrand

const ICONS = {
  gmail: siGmail,
  telegram: siTelegram,
  telegram_bot: siTelegram,
  whatsapp: siWhatsapp,
  github: { ...siGithub, hex: 'F2F2F2' },
  jira: siJira,
  bitbucket: siBitbucket,
  discord: siDiscord,
  claude: siClaude,
  openrouter: siOpenrouter,
  ollama: { ...siOllama, hex: 'F2F2F2' },
} as const

// BrandIcon is decorative by default because a name is always written next to it; pass `label` when it stands alone.
export function BrandIcon({ brand, size = 18, label }: { brand: Brand; size?: number; label?: string }) {
  const a11y = label ? { role: 'img', 'aria-label': label } : { 'aria-hidden': true }
  if (brand === 'generic') return <Bot {...a11y} style={{ width: size, height: size }} className="text-ink-2" />
  if (brand === 'feed') return <Rss {...a11y} style={{ width: size, height: size }} className="text-accent-ink" />
  if (brand === 'slack') return <SlackMark size={size} a11y={a11y} />
  const icon = ICONS[brand]
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" {...a11y}>
      <path fill={`#${icon.hex}`} d={icon.path} />
    </svg>
  )
}

export function BrandTile({ brand, size = 40, className }: { brand: Brand; size?: number; className?: string }) {
  return (
    <span className={cn('flex shrink-0 items-center justify-center rounded-xl bg-hover', className)} style={{ width: size, height: size }}>
      <BrandIcon brand={brand} size={Math.round(size * 0.5)} />
    </span>
  )
}

// Slack is not in simple-icons, and its mark is four colors, so it is drawn here.
function SlackMark({ size, a11y }: { size: number; a11y: object }) {
  return (
    <svg width={size} height={size} viewBox="0 0 127 127" {...a11y}>
      <path
        fill="#E01E5A"
        d="M27.2 80c0 7.3-5.9 13.2-13.2 13.2C6.7 93.2.8 87.3.8 80c0-7.3 5.9-13.2 13.2-13.2h13.2V80zm6.6 0c0-7.3 5.9-13.2 13.2-13.2 7.3 0 13.2 5.9 13.2 13.2v33c0 7.3-5.9 13.2-13.2 13.2-7.3 0-13.2-5.9-13.2-13.2V80z"
      />
      <path
        fill="#36C5F0"
        d="M47 27c-7.3 0-13.2-5.9-13.2-13.2C33.8 6.5 39.7.6 47 .6c7.3 0 13.2 5.9 13.2 13.2V27H47zm0 6.7c7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2H13.9C6.6 60.1.7 54.2.7 46.9c0-7.3 5.9-13.2 13.2-13.2H47z"
      />
      <path
        fill="#2EB67D"
        d="M99.9 46.9c0-7.3 5.9-13.2 13.2-13.2 7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2H99.9V46.9zm-6.6 0c0 7.3-5.9 13.2-13.2 13.2-7.3 0-13.2-5.9-13.2-13.2V13.8C66.9 6.5 72.8.6 80.1.6c7.3 0 13.2 5.9 13.2 13.2v33.1z"
      />
      <path
        fill="#ECB22E"
        d="M80.1 99.8c7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2-7.3 0-13.2-5.9-13.2-13.2V99.8h13.2zm0-6.6c-7.3 0-13.2-5.9-13.2-13.2 0-7.3 5.9-13.2 13.2-13.2h33.1c7.3 0 13.2 5.9 13.2 13.2 0 7.3-5.9 13.2-13.2 13.2H80.1z"
      />
    </svg>
  )
}
