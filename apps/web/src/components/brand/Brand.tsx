import { siBitbucket, siClaude, siDiscord, siGithub, siGmail, siJira, siOllama, siOpenrouter, siTelegram, siWhatsapp } from 'simple-icons'
import { Bot, Hash } from 'lucide-react'
import type { Source } from '@/api/client'
import type { AgentBrand } from '@/lib/agents'
import { cn } from '@/lib/utils'

export type Brand = Source['kind'] | AgentBrand

const ICONS = {
  gmail: siGmail,
  telegram: siTelegram,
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
  // Slack asked to be left out of the icon set, so it gets a plain mark.
  if (brand === 'slack') return <Hash {...a11y} style={{ width: size, height: size }} className="text-[#E01E5A]" />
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
