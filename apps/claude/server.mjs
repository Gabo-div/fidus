import { createServer } from './runner.mjs'

if (!process.env.CLAUDE_CODE_OAUTH_TOKEN) {
  console.error('CLAUDE_CODE_OAUTH_TOKEN is not set')
  process.exit(1)
}

createServer({
  model: process.env.CLAUDE_MODEL || 'haiku',
  timeoutMs: Number(process.env.CLAUDE_TIMEOUT_MS || 600000),
}).listen(8080, () => console.log('claude runner listening on 8080'))
