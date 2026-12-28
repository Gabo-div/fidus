import { ExternalLink, Loader2 } from 'lucide-react'
import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { useIntegrations, useSetBot, useStartBot } from '@/api/queries'
import type { BotStartLink, BotStartRequest, Integration, SetBotAnswer, SetBotRequest } from '@/api/types/api'
import { BrandTile } from '@/components/brand/Brand'
import { SOURCE_KINDS } from '@/components/tasks/sourceMeta'
import { Button } from '@/components/ui/Button'
import { Field } from '@/components/ui/Field'
import { Input } from '@/components/ui/Input'
import { CodeStep } from './CodeStep'
import { Failure, GROUP_PRIVACY, Notice, Section } from './parts'
import type { BotLink } from './useBotLink'
import { useWithCode } from './useWithCode'

const STATUS: Record<string, string> = { connected: 'Working', error: 'Not working', disconnected: 'Not connected' }

const text = 'text-[13px] leading-[18px] break-words text-ink-2'

type TokenProps = { id: number; replacing?: boolean; onSaved: (answer: SetBotAnswer) => void }

// TokenForm sends a token from @BotFather. The field is emptied as it goes and never filled again.
export function TokenForm({ id, replacing, onSaved }: TokenProps) {
  const field = useId()
  const root = useRef<HTMLDivElement>(null)
  const [token, setToken] = useState('')
  const set = useSetBot()
  const flow = useWithCode(async (body: SetBotRequest) => {
    try {
      onSaved(await set.mutateAsync({ id, body }))
    } finally {
      // The mutation keeps what it sent until it is reset.
      set.reset()
    }
  })

  function submit(e: FormEvent) {
    e.preventDefault()
    if (!token.trim() || flow.pending) return
    flow.send({ token: token.trim() })
    setToken('')
  }

  return (
    <div ref={root} tabIndex={-1} className="flex min-w-0 flex-col outline-none">
      {flow.code.open ? (
        <CodeStep
          error={flow.code.error}
          pending={flow.pending}
          onSubmit={flow.code.submit}
          onCancel={() => {
            flow.code.cancel()
            root.current?.focus()
          }}
        />
      ) : (
        <form onSubmit={submit} className="flex flex-col gap-3">
          {replacing ? (
            <p className={text}>Paste the new token from @BotFather. The token of another bot starts over: nobody connected, no chats and no access.</p>
          ) : (
            <ol className={`${text} list-decimal pl-5`}>
              <li>In Telegram, open @BotFather and send /newbot.</li>
              <li>Give the bot a name, and a username that ends in “bot”.</li>
              <li>Paste the token it answers with here. Use a bot that nothing else uses.</li>
              <li>{GROUP_PRIVACY}</li>
            </ol>
          )}
          <Field id={field} label="Bot token">
            <Input id={field} type="password" autoComplete="new-password" value={token} onChange={(e) => setToken(e.target.value)} />
          </Field>
          {flow.error && <Failure>{flow.error}</Failure>}
          <Button size="sm" variant="primary" type="submit" className="self-start" disabled={!token.trim() || flow.pending}>
            {replacing ? 'Replace token' : 'Add bot'}
          </Button>
        </form>
      )}
    </div>
  )
}

// NewLink asks for another link to press Start with. It decides who is "me", so the server asks for a code.
function NewLink({ id, onLink }: { id: number; onLink: (link: BotStartLink) => void }) {
  const root = useRef<HTMLDivElement>(null)
  const start = useStartBot()
  const flow = useWithCode(async (body: BotStartRequest) => {
    const link = await start.mutateAsync({ id, body })
    start.reset()
    onLink(link)
  })

  return (
    <div ref={root} tabIndex={-1} className="flex min-w-0 flex-col gap-2.5 outline-none">
      {flow.code.open ? (
        <CodeStep
          error={flow.code.error}
          pending={flow.pending}
          onSubmit={flow.code.submit}
          onCancel={() => {
            flow.code.cancel()
            root.current?.focus()
          }}
        />
      ) : (
        <>
          {flow.error && <Failure>{flow.error}</Failure>}
          <Button size="sm" className="self-start" disabled={flow.pending} onClick={() => flow.send({})}>
            Connect yourself
          </Button>
        </>
      )}
    </div>
  )
}

function StartLink({ url, again }: { url: string; again: boolean }) {
  const ref = useRef<HTMLAnchorElement>(null)
  useEffect(() => ref.current?.focus(), [])
  return (
    <div className="flex min-w-0 flex-col gap-2.5">
      <p className={text}>Open this in the Telegram account that should be you, and press Start. The link works once, for one hour.</p>
      <a
        ref={ref}
        href={url}
        target="_blank"
        rel="noreferrer"
        className="inline-flex items-center gap-2 self-start rounded-full bg-ink px-4 py-2 text-[13px] font-semibold text-canvas"
      >
        Connect yourself <ExternalLink aria-hidden className="size-3.5" />
      </a>
      <p role="status" className="flex items-center gap-2 text-xs text-muted">
        {!again && <Loader2 aria-hidden className="size-3.5 shrink-0 animate-spin" />}
        {again ? 'The name above changes once another account has pressed Start.' : 'Waiting for Start…'}
      </p>
    </div>
  )
}

type Props = {
  integration: Integration
  link: BotLink
  onReplace: () => void
  onRemove: (username: string) => void
}

// BotAccount is the bot an integration can speak through instead of the owner's own accounts.
export function BotAccount({ integration: { id, bot, grants }, link, onReplace, onRemove }: Props) {
  // Nothing tells the page that Start was pressed, so it asks while a link is out.
  useIntegrations({ every: !!bot && !!link.url && 2000 })

  return (
    <Section title="Its own bot account">
      {!bot ? (
        <>
          <p className={text}>It can speak as itself through a Telegram bot, instead of as you.</p>
          <TokenForm id={id} onSaved={(answer) => link.start(answer.start)} />
        </>
      ) : (
        <>
          <div className="flex min-w-0 items-center gap-3">
            <BrandTile brand="telegram_bot" size={36} />
            <span className="flex min-w-0 flex-col">
              <span className="text-[14px] font-medium break-all">{bot.username}</span>
              <span className="text-[12.5px] text-muted">
                {SOURCE_KINDS.telegram_bot.label} · {STATUS[bot.status] ?? bot.status}
              </span>
            </span>
          </div>
          {bot.status !== 'connected' && bot.last_error && <Failure>{bot.last_error}</Failure>}
          {!bot.owner_name ? (
            <p className={text}>Nobody is connected yet. Until then it answers no one.</p>
          ) : link.connected ? (
            <Notice>{`${bot.owner_name} is connected as you.`}</Notice>
          ) : (
            <p className={text}>{`${bot.owner_name} is connected as you.`}</p>
          )}
          {!bot.owner_name && grants.some((g) => g.source_id === bot.source_id) && (
            <p className={text}>Your chat with it will get the permissions you already chose for this bot.</p>
          )}
          {bot.owner_name && (
            <p className={text}>
              A new link can move the bot to another account: the one connected now loses the bot, and what waited for it is dropped. What you chose for its
              chat stays.
            </p>
          )}
          {link.expired && <Notice>That link has expired.</Notice>}
          {link.url ? <StartLink url={link.url} again={!!bot.owner_name} /> : <NewLink id={id} onLink={(next) => link.start(next, bot.owner_name)} />}
          <div className="flex flex-wrap gap-2.5">
            <Button size="sm" onClick={onReplace}>
              Replace token
            </Button>
            <Button size="sm" variant="danger" onClick={() => onRemove(bot.username)}>
              Remove
            </Button>
          </div>
        </>
      )}
    </Section>
  )
}
