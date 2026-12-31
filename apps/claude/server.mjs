import { createServer } from './runner.mjs'

// Fidus runs this beside itself and reaches it through a socket; on its own it listens on a port.
const address = process.env.CLAUDE_SOCKET || Number(process.env.PORT || 8080)

createServer({
  model: process.env.CLAUDE_MODEL || 'haiku',
  timeoutMs: Number(process.env.CLAUDE_TIMEOUT_MS || 600000),
}).listen(address, () => console.log(`claude runner listening on ${address}`))
