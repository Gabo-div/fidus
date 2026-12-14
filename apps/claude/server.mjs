import { createServer } from './runner.mjs'

createServer({
  model: process.env.CLAUDE_MODEL || 'haiku',
  timeoutMs: Number(process.env.CLAUDE_TIMEOUT_MS || 600000),
}).listen(8080, () => console.log('claude runner listening on 8080'))
