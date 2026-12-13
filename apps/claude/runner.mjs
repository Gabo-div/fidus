import http from 'node:http'
import { spawn } from 'node:child_process'

export function claudeArgs({ system, schema, model }) {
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

// The agent's token, when the request carries one, is given to Claude Code for that run only.
function bearer(request) {
  const match = /^Bearer (\S+)$/.exec(request.headers.authorization ?? '')
  return match?.[1]
}

function claudeEnv(token) {
  return token ? { ...process.env, CLAUDE_CODE_OAUTH_TOKEN: token } : process.env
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

function runClaude({ bin, args, input, token, timeoutMs }) {
  return new Promise((resolve, reject) => {
    const child = spawn(bin, args, { stdio: ['pipe', 'pipe', 'pipe'], env: claudeEnv(token) })
    let stdout = ''
    let timedOut = false
    const timer = setTimeout(() => {
      timedOut = true
      child.kill('SIGKILL')
    }, timeoutMs)
    child.stdout.on('data', (chunk) => (stdout += chunk))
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

function readJson(request) {
  return new Promise((resolve, reject) => {
    let body = ''
    request.on('data', (chunk) => (body += chunk))
    request.on('end', () => {
      try {
        resolve(JSON.parse(body || '{}'))
      } catch (error) {
        reject(error)
      }
    })
    request.on('error', reject)
  })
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

export function createServer({ bin = 'claude', model, timeoutMs }) {
  let queue = Promise.resolve()
  const send = (response, status, body) => {
    response.writeHead(status, { 'content-type': 'application/json' })
    response.end(JSON.stringify(body))
  }

  return http.createServer(async (request, response) => {
    if (request.method === 'GET' && request.url === '/health') {
      const logged_in = await authStatus(bin, bearer(request))
      return send(response, logged_in ? 200 : 503, { ok: logged_in, logged_in })
    }
    if (request.method === 'GET' && request.url === '/models') {
      return send(response, 200, { data: MODELS, default: model })
    }
    if (request.method !== 'POST' || request.url !== '/run') return send(response, 404, { error: 'not found' })

    let job
    try {
      job = await readJson(request)
    } catch {
      return send(response, 400, { error: 'body must be JSON' })
    }
    if (typeof job.system !== 'string' || typeof job.prompt !== 'string') return send(response, 400, { error: 'system and prompt are required' })
    if (job.model !== undefined && (typeof job.model !== 'string' || !MODEL_NAME.test(job.model))) {
      return send(response, 400, { error: 'model must be a model name such as sonnet or claude-sonnet-5-5' })
    }

    // One run at a time keeps the subscription from being hit in parallel.
    const run = queue.then(() =>
      runClaude({
        bin,
        args: claudeArgs({ system: job.system, schema: job.schema, model: job.model ?? model }),
        input: userMessage(job.prompt, job.images),
        token: bearer(request),
        timeoutMs,
      }),
    )
    queue = run.catch(() => {})
    try {
      send(response, 200, await run)
    } catch (error) {
      // Only the failure reason is returned or logged, never the prompt.
      console.error(error.message)
      send(response, error instanceof Timeout ? 504 : 502, { error: error.message })
    }
  })
}
