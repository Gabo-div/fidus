import http from 'node:http'
import { spawn } from 'node:child_process'
import { createHash } from 'node:crypto'

export function claudeArgs({ system, schema, model, stream }) {
  const args = [
    '-p',
    // Email text is untrusted: Claude gets no tools, no MCP servers and no memory between runs.
    '--tools',
    '',
    '--strict-mcp-config',
    '--no-session-persistence',
    '--input-format',
    'stream-json',
    '--output-format',
    'stream-json',
    '--verbose',
    '--model',
    model,
    '--system-prompt',
    system,
  ]
  if (schema) args.push('--json-schema', JSON.stringify(schema))
  if (stream) args.push('--include-partial-messages')
  return args
}

export function userMessage(prompt, images = []) {
  const content = [...images.map(({ media_type, data }) => ({ type: 'image', source: { type: 'base64', media_type, data } })), { type: 'text', text: prompt }]
  return JSON.stringify({ type: 'user', message: { role: 'user', content }, parent_tool_use_id: null }) + '\n'
}

export function parseResult(stdout) {
  const result = stdout
    .split('\n')
    .filter((line) => line.trim())
    .map((line) => {
      try {
        return JSON.parse(line)
      } catch {
        return {}
      }
    })
    .findLast((message) => message.type === 'result')
  if (!result) throw new Error('Claude Code returned no result')
  if (result.is_error || result.subtype !== 'success')
    throw new Error(`Claude Code failed: ${result.subtype}${result.result ? ' ' + String(result.result).slice(0, 300) : ''}`)
  return { output: result.structured_output ?? result.result, cost_usd: result.total_cost_usd }
}

class Timeout extends Error {}

class TooLarge extends Error {}

// The agent's token, when the request carries one, is given to Claude Code for that run only.
function bearer(request) {
  const match = /^Bearer (\S+)$/.exec(request.headers.authorization ?? '')
  return match?.[1]
}

function claudeEnv(token) {
  return { ...process.env, CLAUDE_CODE_OAUTH_TOKEN: token }
}

function authStatus(bin, token) {
  return new Promise((resolve) => {
    const child = spawn(bin, ['auth', 'status'], { stdio: ['ignore', 'pipe', 'ignore'], env: claudeEnv(token) })
    let stdout = ''
    const timer = setTimeout(() => child.kill('SIGKILL'), 15000)
    child.stdout.on('data', (chunk) => (stdout += chunk))
    child.on('error', () => resolve(false))
    child.on('close', () => {
      clearTimeout(timer)
      try {
        resolve(JSON.parse(stdout).loggedIn === true)
      } catch {
        resolve(false)
      }
    })
  })
}

// deltaOf is the piece of the answer a partial event carries: text, or the JSON of a structured output as it is written.
export function deltaOf(line) {
  let message
  try {
    message = JSON.parse(line)
  } catch {
    return undefined
  }
  const event = message?.type === 'stream_event' ? message.event : undefined
  if (event?.type !== 'content_block_delta') return undefined
  const text = event.delta?.partial_json ?? event.delta?.text
  return typeof text === 'string' && text ? text : undefined
}

function runClaude({ bin, args, input, token, timeoutMs, onDelta }) {
  return new Promise((resolve, reject) => {
    const child = spawn(bin, args, { stdio: ['pipe', 'pipe', 'pipe'], env: claudeEnv(token) })
    let stdout = ''
    let partial = ''
    let timedOut = false
    const timer = setTimeout(() => {
      timedOut = true
      child.kill('SIGKILL')
    }, timeoutMs)
    child.stdout.on('data', (chunk) => {
      stdout += chunk
      if (!onDelta) return
      partial += chunk
      const lines = partial.split('\n')
      partial = lines.pop()
      for (const line of lines) {
        const text = deltaOf(line)
        if (text) onDelta(text)
      }
    })
    child.stderr.resume()
    child.on('error', (error) => {
      clearTimeout(timer)
      reject(error)
    })
    child.on('close', () => {
      clearTimeout(timer)
      if (timedOut) return reject(new Timeout(`Claude Code took longer than ${timeoutMs} ms`))
      try {
        resolve(parseResult(stdout))
      } catch (error) {
        reject(error)
      }
    })
    child.stdin.end(input)
  })
}

function readJson(request, maxBytes) {
  return new Promise((resolve, reject) => {
    if (Number(request.headers['content-length']) > maxBytes) return reject(new TooLarge())
    const chunks = []
    let size = 0
    request.on('data', (chunk) => {
      size += chunk.length
      if (size > maxBytes) {
        request.removeAllListeners('data')
        request.pause()
        return reject(new TooLarge())
      }
      chunks.push(chunk)
    })
    request.on('end', () => {
      try {
        resolve(JSON.parse(Buffer.concat(chunks).toString() || '{}'))
      } catch (error) {
        reject(error)
      }
    })
    request.on('error', reject)
  })
}

// At most `max` holders at once; a caller that waits longer than `waitMs` gets false and no slot.
function slots(max, waitMs) {
  let free = max
  const waiting = []
  const release = () => {
    const next = waiting.shift()
    if (next) next()
    else free++
  }
  const acquire = () => {
    if (free > 0) {
      free--
      return Promise.resolve(true)
    }
    return new Promise((resolve) => {
      const grant = () => {
        clearTimeout(timer)
        resolve(true)
      }
      const timer = setTimeout(() => {
        waiting.splice(waiting.indexOf(grant), 1)
        resolve(false)
      }, waitMs)
      waiting.push(grant)
    })
  }
  return { acquire, release }
}

// Concurrent checks for one token share a single `claude auth status`, and the answer is kept briefly.
// Distinct tokens share a few process slots, so a flood of made-up tokens cannot start a process each.
function healthChecker({ bin, cacheMs, maxChecks, waitMs }) {
  const cache = new Map()
  const limit = slots(maxChecks, waitMs)
  const check = async (token) => {
    if (!(await limit.acquire())) return { loggedIn: false, checked: false }
    try {
      return { loggedIn: await authStatus(bin, token), checked: true }
    } finally {
      limit.release()
    }
  }
  return (token) => {
    const now = Date.now()
    for (const [key, entry] of cache) if (entry.expires <= now) cache.delete(key)
    const key = createHash('sha256').update(token).digest('hex')
    let entry = cache.get(key)
    if (!entry) {
      const current = { expires: Infinity, result: check(token) }
      current.result.then(({ checked }) => {
        if (checked) current.expires = Date.now() + cacheMs
        else if (cache.get(key) === current) cache.delete(key)
      })
      cache.set(key, current)
      entry = current
    }
    return entry.result.then(({ loggedIn }) => loggedIn)
  }
}

// MODELS are what --model accepts: the aliases follow the newest model of each family, the IDs pin one.
export const MODELS = [
  { id: 'haiku', name: 'Haiku (latest)' },
  { id: 'sonnet', name: 'Sonnet (latest)' },
  { id: 'opus', name: 'Opus (latest)' },
  { id: 'claude-haiku-5-5', name: 'Claude Haiku 5.5' },
  { id: 'claude-sonnet-5-5', name: 'Claude Sonnet 5.5' },
  { id: 'claude-opus-5-5', name: 'Claude Opus 5.5' },
  { id: 'claude-fable-5-2', name: 'Claude Fable 5.2' },
]

// A model name goes straight into Claude Code's arguments, so only a plain name is accepted.
const MODEL_NAME = /^[a-z0-9][a-z0-9.-]{0,63}$/i

export function createServer({
  bin = 'claude',
  model,
  timeoutMs,
  serviceToken,
  maxBodyBytes = 16 * 1024 * 1024,
  maxQueue = 20,
  healthCacheMs = 30000,
  maxHealthChecks = 2,
  healthWaitMs = 5000,
  log = console.warn,
}) {
  // The service's own token is only for the legacy n8n workflow, which sends none.
  if (serviceToken) log('CLAUDE_CODE_OAUTH_TOKEN is set: requests without a token run on the service subscription')
  const tokenOf = (request) => bearer(request) || serviceToken || undefined
  const health = healthChecker({ bin, cacheMs: healthCacheMs, maxChecks: maxHealthChecks, waitMs: healthWaitMs })
  let queue = Promise.resolve()
  let pending = 0
  const send = (response, status, body, headers = {}) => {
    response.writeHead(status, { 'content-type': 'application/json', ...headers })
    response.end(JSON.stringify(body))
  }

  return http.createServer(async (request, response) => {
    if (request.method === 'GET' && request.url === '/health') {
      const token = tokenOf(request)
      const logged_in = token ? await health(token) : false
      return send(response, logged_in ? 200 : 503, { ok: logged_in, logged_in })
    }
    if (request.method === 'GET' && request.url === '/models') {
      return send(response, 200, { data: MODELS, default: model })
    }
    if (request.method !== 'POST' || request.url !== '/run') return send(response, 404, { error: 'not found' })

    const token = tokenOf(request)
    if (!token) return send(response, 401, { error: 'a Bearer token is required' })
    if (pending >= maxQueue) return send(response, 429, { error: 'too many runs queued, try again later' })
    pending++
    try {
      let job
      try {
        job = await readJson(request, maxBodyBytes)
      } catch (error) {
        if (error instanceof TooLarge) return send(response, 413, { error: `body is over ${maxBodyBytes} bytes` }, { connection: 'close' })
        return send(response, 400, { error: 'body must be JSON' })
      }
      if (typeof job.system !== 'string' || typeof job.prompt !== 'string') return send(response, 400, { error: 'system and prompt are required' })
      if (job.model !== undefined && (typeof job.model !== 'string' || !MODEL_NAME.test(job.model))) {
        return send(response, 400, { error: 'model must be a model name such as sonnet or claude-sonnet-5-5' })
      }

      const stream = job.stream === true
      const line = (body) => response.write(JSON.stringify(body) + '\n')
      // One run at a time keeps the subscription from being hit in parallel.
      const run = queue.then(() => {
        if (stream) response.writeHead(200, { 'content-type': 'application/x-ndjson', 'cache-control': 'no-store' })
        return runClaude({
          bin,
          args: claudeArgs({ system: job.system, schema: job.schema, model: job.model ?? model, stream }),
          input: userMessage(job.prompt, job.images),
          token,
          timeoutMs,
          onDelta: stream ? (text) => line({ type: 'delta', text }) : undefined,
        })
      })
      queue = run.catch(() => {})
      if (stream) {
        try {
          line({ type: 'result', ...(await run) })
        } catch (error) {
          // Only the failure reason is sent or logged, never the prompt.
          console.error(error.message)
          line({ type: 'error', error: error.message })
        }
        return response.end()
      }
      try {
        send(response, 200, await run)
      } catch (error) {
        // Only the failure reason is returned or logged, never the prompt.
        console.error(error.message)
        send(response, error instanceof Timeout ? 504 : 502, { error: error.message })
      }
    } finally {
      pending--
    }
  })
}
