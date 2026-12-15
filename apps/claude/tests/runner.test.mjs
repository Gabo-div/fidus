import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { test } from 'node:test'
import { claudeArgs, userMessage, parseResult, createServer } from '../runner.mjs'

test('runs Claude Code with no tools, no MCP servers and no saved session', () => {
  const schema = { type: 'object', properties: { tasks: { type: 'array' } }, required: ['tasks'] }
  const args = claudeArgs({ system: 'Extract tasks.', schema, model: 'opus' })
  assert.equal(args[0], '-p')
  assert.deepEqual(args.slice(args.indexOf('--tools'), args.indexOf('--tools') + 2), ['--tools', ''])
  for (const flag of ['--strict-mcp-config', '--no-session-persistence', '--verbose']) assert.ok(args.includes(flag), flag)
  const value = (flag) => args[args.indexOf(flag) + 1]
  assert.equal(value('--input-format'), 'stream-json')
  assert.equal(value('--output-format'), 'stream-json')
  assert.equal(value('--model'), 'opus')
  assert.equal(value('--system-prompt'), 'Extract tasks.')
  assert.deepEqual(JSON.parse(value('--json-schema')), schema)
  assert.ok(!claudeArgs({ system: 's', model: 'opus' }).includes('--json-schema'))
})

test('sends pictures before the text in one user message', () => {
  const line = userMessage('Describe it', [{ media_type: 'image/png', data: 'AAAA' }])
  assert.ok(line.endsWith('\n'))
  const message = JSON.parse(line)
  assert.equal(message.type, 'user')
  assert.deepEqual(message.message.content, [
    { type: 'image', source: { type: 'base64', media_type: 'image/png', data: 'AAAA' } },
    { type: 'text', text: 'Describe it' },
  ])
  assert.deepEqual(JSON.parse(userMessage('Hi')).message.content, [{ type: 'text', text: 'Hi' }])
})

const stream = (...lines) => lines.map((line) => JSON.stringify(line)).join('\n') + '\n'

test('reads the structured output, or the text when there is no schema, from the final result', () => {
  const done = { type: 'result', subtype: 'success', is_error: false, result: '{"tasks":[]}', structured_output: { tasks: [] }, total_cost_usd: 0.01 }
  assert.deepEqual(parseResult(stream({ type: 'system', subtype: 'init' }, { type: 'assistant' }, done)), { output: { tasks: [] }, cost_usd: 0.01 })
  assert.deepEqual(parseResult(stream({ ...done, structured_output: undefined, result: 'Buenos días' })), { output: 'Buenos días', cost_usd: 0.01 })
})

test('a failed or missing result is an error that names the reason', () => {
  assert.throws(
    () => parseResult(stream({ type: 'result', subtype: 'error_max_structured_output_retries', is_error: true })),
    /error_max_structured_output_retries/,
  )
  assert.throws(() => parseResult(stream({ type: 'result', subtype: 'success', is_error: true, result: 'Invalid API key' })), /Invalid API key/)
  assert.throws(() => parseResult(stream({ type: 'assistant' })), /no result/)
  assert.throws(() => parseResult(''), /no result/)
})

function fakeClaude(script) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'fake-claude-'))
  const bin = path.join(dir, 'claude')
  fs.writeFileSync(bin, '#!/usr/bin/env node\n' + script, { mode: 0o755 })
  return { bin, dir }
}

async function withServer(options, run) {
  const server = createServer({ model: 'opus', timeoutMs: 5000, serviceToken: 'sk-ant-oat-service', log: () => {}, ...options })
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve))
  const url = `http://127.0.0.1:${server.address().port}`
  try {
    return await run(url)
  } finally {
    server.close()
  }
}

const post = (url, body) => fetch(url + '/run', { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify(body) })

test('POST /run returns what Claude produced for the given prompt', async () => {
  const { bin } = fakeClaude(`
let input = '';
process.stdin.on('data', (chunk) => (input += chunk));
process.stdin.on('end', () => {
  const text = JSON.parse(input).message.content.at(-1).text;
  const args = process.argv.slice(2);
  console.log(JSON.stringify({ type: 'result', subtype: 'success', is_error: false, structured_output: { echo: text, model: args[args.indexOf('--model') + 1] }, total_cost_usd: 0 }));
});`)
  await withServer({ bin }, async (url) => {
    const response = await post(url, { system: 's', prompt: 'hola', schema: { type: 'object' } })
    assert.equal(response.status, 200)
    assert.deepEqual(await response.json(), { output: { echo: 'hola', model: 'opus' }, cost_usd: 0 })
    assert.equal((await post(url, { system: 's' })).status, 400)
  })
})

test('runs one at a time, so the subscription is never hit in parallel', async () => {
  const { bin, dir } = fakeClaude(`
const fs = require('fs');
const log = process.env.FAKE_LOG;
fs.appendFileSync(log, 'start\\n');
process.stdin.resume();
process.stdin.on('end', () => setTimeout(() => {
  fs.appendFileSync(log, 'end\\n');
  console.log(JSON.stringify({ type: 'result', subtype: 'success', is_error: false, result: 'ok' }));
}, 150));`)
  const log = path.join(dir, 'log')
  process.env.FAKE_LOG = log
  await withServer({ bin }, async (url) => {
    const responses = await Promise.all([post(url, { system: 's', prompt: 'a' }), post(url, { system: 's', prompt: 'b' })])
    assert.deepEqual(
      responses.map((response) => response.status),
      [200, 200],
    )
  })
  assert.equal(fs.readFileSync(log, 'utf8'), 'start\nend\nstart\nend\n')
})

test('a failure or a hung run is reported without echoing the prompt', async () => {
  const failing = fakeClaude(
    `process.stdin.resume(); process.stdin.on('end', () => { console.log(JSON.stringify({ type: 'result', subtype: 'error_during_execution', is_error: true })); process.exit(1); });`,
  )
  await withServer({ bin: failing.bin }, async (url) => {
    const response = await post(url, { system: 's', prompt: 'secreto del correo' })
    assert.equal(response.status, 502)
    const body = await response.text()
    assert.match(body, /error_during_execution/)
    assert.doesNotMatch(body, /secreto/)
  })
  const hung = fakeClaude(`process.stdin.resume(); setInterval(() => {}, 1000);`)
  await withServer({ bin: hung.bin, timeoutMs: 300 }, async (url) => {
    assert.equal((await post(url, { system: 's', prompt: 'x' })).status, 504)
  })
})

test('GET /health reports whether Claude Code is logged in, without spending usage', async () => {
  const loggedIn = fakeClaude(`
const args = process.argv.slice(2).join(' ');
if (args !== 'auth status') process.exit(2);
console.log(JSON.stringify({ loggedIn: process.env.FAKE_LOGGED_IN === '1', authMethod: 'oauth_token' }));`)
  process.env.FAKE_LOGGED_IN = '1'
  await withServer({ bin: loggedIn.bin }, async (url) => {
    const response = await fetch(url + '/health')
    assert.equal(response.status, 200)
    assert.deepEqual(await response.json(), { ok: true, logged_in: true })
  })
  process.env.FAKE_LOGGED_IN = '0'
  await withServer({ bin: loggedIn.bin }, async (url) => {
    const response = await fetch(url + '/health')
    assert.equal(response.status, 503)
    assert.deepEqual(await response.json(), { ok: false, logged_in: false })
  })
})

test('POST /run uses the model of the request, and only a plain model name', async () => {
  const { bin } = fakeClaude(`
process.stdin.resume();
process.stdin.on('end', () => {
  const args = process.argv.slice(2);
  console.log(JSON.stringify({ type: 'result', subtype: 'success', is_error: false, structured_output: { model: args[args.indexOf('--model') + 1] } }));
});`)
  await withServer({ bin }, async (url) => {
    const chosen = await post(url, { system: 's', prompt: 'x', model: 'claude-sonnet-5-5' })
    assert.deepEqual((await chosen.json()).output, { model: 'claude-sonnet-5-5' })
    const fallback = await post(url, { system: 's', prompt: 'x' })
    assert.deepEqual((await fallback.json()).output, { model: 'opus' })
    for (const model of ['--dangerously-skip-permissions', 'opus sonnet', 'a'.repeat(100), 7]) {
      assert.equal((await post(url, { system: 's', prompt: 'x', model })).status, 400, String(model))
    }
  })
})

test('GET /models lists the models Claude Code accepts, with the default', async () => {
  await withServer({}, async (url) => {
    const response = await fetch(url + '/models')
    assert.equal(response.status, 200)
    const body = await response.json()
    const ids = body.data.map((m) => m.id)
    for (const id of ['haiku', 'sonnet', 'opus', 'claude-opus-5-5', 'claude-sonnet-5-5', 'claude-haiku-5-5']) assert.ok(ids.includes(id), id)
    assert.equal(body.default, 'opus')
    assert.ok(body.data.every((m) => m.name))
  })
})

test('POST /run and GET /health hand Claude Code the token of the request, for that run only', async () => {
  const { bin } = fakeClaude(`
const token = process.env.CLAUDE_CODE_OAUTH_TOKEN || '';
if (process.argv[2] === 'auth') {
  console.log(JSON.stringify({ loggedIn: token === 'sk-ant-oat-good' }));
} else {
  process.stdin.resume();
  process.stdin.on('end', () => console.log(JSON.stringify({ type: 'result', subtype: 'success', is_error: false, structured_output: { token } })));
}`)
  const previous = process.env.CLAUDE_CODE_OAUTH_TOKEN
  process.env.CLAUDE_CODE_OAUTH_TOKEN = 'sk-ant-oat-from-env'
  try {
    await withServer({ bin }, async (url) => {
      const withToken = await fetch(url + '/run', {
        method: 'POST',
        headers: { 'content-type': 'application/json', authorization: 'Bearer sk-ant-oat-good' },
        body: JSON.stringify({ system: 's', prompt: 'x' }),
      })
      assert.deepEqual((await withToken.json()).output, { token: 'sk-ant-oat-good' })
      const health = (token) => fetch(url + '/health', { headers: { authorization: `Bearer ${token}` } })
      assert.equal((await health('sk-ant-oat-good')).status, 200)
      assert.equal((await health('sk-ant-oat-bad')).status, 503)
    })
  } finally {
    if (previous === undefined) delete process.env.CLAUDE_CODE_OAUTH_TOKEN
    else process.env.CLAUDE_CODE_OAUTH_TOKEN = previous
  }
})

function spawnCounter() {
  const { bin, dir } = fakeClaude(`
const fs = require('fs');
fs.appendFileSync(process.env.FAKE_SPAWNS, (process.argv[2] === 'auth' ? 'auth' : 'run') + '\\n');
const token = process.env.CLAUDE_CODE_OAUTH_TOKEN || '';
if (process.argv[2] === 'auth') {
  console.log(JSON.stringify({ loggedIn: token.startsWith('sk-ant-oat-') }));
} else {
  process.stdin.resume();
  process.stdin.on('end', () => setTimeout(() => console.log(JSON.stringify({ type: 'result', subtype: 'success', is_error: false, structured_output: { token } })), Number(process.env.FAKE_DELAY || 0)));
}`)
  const log = path.join(dir, 'spawns')
  process.env.FAKE_SPAWNS = log
  return { bin, spawns: () => (fs.existsSync(log) ? fs.readFileSync(log, 'utf8').split('\n').filter(Boolean) : []) }
}

const authorized = (token) => ({ 'content-type': 'application/json', authorization: `Bearer ${token}` })

test('a body over the limit gets 413 and runs nothing', async () => {
  const { bin, spawns } = spawnCounter()
  await withServer({ bin, maxBodyBytes: 1024 }, async (url) => {
    assert.equal((await post(url, { system: 's', prompt: 'x'.repeat(4096) })).status, 413)
    const chunks = new ReadableStream({
      start(controller) {
        for (let i = 0; i < 8; i++) controller.enqueue(new TextEncoder().encode('x'.repeat(512)))
        controller.close()
      },
    })
    const chunked = await fetch(url + '/run', { method: 'POST', headers: { 'content-type': 'application/json' }, body: chunks, duplex: 'half' })
    assert.equal(chunked.status, 413)
    assert.equal((await post(url, { system: 's', prompt: 'x' })).status, 200)
  })
  assert.deepEqual(spawns(), ['run'])
})

test('the default body limit fits a 5 MiB picture with its prompt', async () => {
  const { bin } = spawnCounter()
  await withServer({ bin }, async (url) => {
    const data = Buffer.alloc(5 * 1024 * 1024).toString('base64')
    const response = await post(url, { system: 's', prompt: 'x', images: [{ media_type: 'image/png', data }] })
    assert.equal(response.status, 200)
  })
})

test('runs beyond the queue limit get 429 instead of waiting', async () => {
  const { bin, spawns } = spawnCounter()
  process.env.FAKE_DELAY = '300'
  try {
    await withServer({ bin, maxQueue: 2 }, async (url) => {
      const responses = await Promise.all([1, 2, 3, 4].map(() => post(url, { system: 's', prompt: 'x' })))
      assert.deepEqual(responses.map((response) => response.status).sort(), [200, 200, 429, 429])
      assert.equal((await post(url, { system: 's', prompt: 'x' })).status, 200)
    })
  } finally {
    delete process.env.FAKE_DELAY
  }
  assert.equal(spawns().length, 3)
})

test('concurrent GET /health calls for one token share one check, cached briefly', async () => {
  const { bin, spawns } = spawnCounter()
  await withServer({ bin, healthCacheMs: 200 }, async (url) => {
    const health = (token) => fetch(url + '/health', { headers: { authorization: `Bearer ${token}` } })
    const statuses = await Promise.all([1, 2, 3, 4, 5].map(() => health('sk-ant-oat-a').then((response) => response.status)))
    assert.deepEqual(statuses, [200, 200, 200, 200, 200])
    assert.equal((await health('sk-ant-oat-a')).status, 200)
    assert.equal(spawns().length, 1)
    assert.equal((await health('bad-token')).status, 503)
    assert.equal(spawns().length, 2)
    await new Promise((resolve) => setTimeout(resolve, 300))
    assert.equal((await health('sk-ant-oat-a')).status, 200)
    assert.equal(spawns().length, 3)
  })
})

test('without a service token, a request with no token of its own gets 401 and runs nothing', async () => {
  const { bin, spawns } = spawnCounter()
  await withServer({ bin, serviceToken: '' }, async (url) => {
    const response = await post(url, { system: 's', prompt: 'x' })
    assert.equal(response.status, 401)
    assert.doesNotMatch(await response.text(), /sk-ant/)
    const health = await fetch(url + '/health')
    assert.equal(health.status, 503)
    assert.deepEqual(await health.json(), { ok: false, logged_in: false })
    assert.deepEqual(spawns(), [])
    const own = await fetch(url + '/run', { method: 'POST', headers: authorized('sk-ant-oat-agent'), body: JSON.stringify({ system: 's', prompt: 'x' }) })
    assert.deepEqual((await own.json()).output, { token: 'sk-ant-oat-agent' })
  })
})

test('a request with no token uses the service token, and the server says so once at startup without the value', async () => {
  const { bin } = spawnCounter()
  const lines = []
  await withServer({ bin, serviceToken: 'sk-ant-oat-service-secret', log: (line) => lines.push(line) }, async (url) => {
    assert.deepEqual((await (await post(url, { system: 's', prompt: 'x' })).json()).output, { token: 'sk-ant-oat-service-secret' })
  })
  assert.equal(lines.length, 1)
  assert.match(lines[0], /without a token/)
  assert.doesNotMatch(lines[0], /sk-ant/)
  const quiet = []
  createServer({ model: 'opus', timeoutMs: 1000, serviceToken: '', log: (line) => quiet.push(line) })
  assert.deepEqual(quiet, [])
})

function slowAuth(delayMs) {
  const { bin, dir } = fakeClaude(`
const fs = require('fs');
const log = process.env.FAKE_AUTH_LOG;
fs.appendFileSync(log, 'start\\n');
setTimeout(() => {
  fs.appendFileSync(log, 'end\\n');
  console.log(JSON.stringify({ loggedIn: (process.env.CLAUDE_CODE_OAUTH_TOKEN || '').startsWith('sk-ant-oat-') }));
}, ${delayMs});`)
  const log = path.join(dir, 'auth')
  process.env.FAKE_AUTH_LOG = log
  const events = () => (fs.existsSync(log) ? fs.readFileSync(log, 'utf8').split('\n').filter(Boolean) : [])
  const peak = () => {
    let running = 0
    let max = 0
    for (const event of events()) {
      running += event === 'start' ? 1 : -1
      max = Math.max(max, running)
    }
    return max
  }
  return { bin, started: () => events().filter((event) => event === 'start').length, peak }
}

const healthOf = (url, token) => fetch(url + '/health', { headers: { authorization: `Bearer ${token}` } })

test('GET /health with many distinct tokens runs at most two checks at a time', async () => {
  const { bin, peak } = slowAuth(100)
  await withServer({ bin, healthWaitMs: 2000 }, async (url) => {
    const tokens = [1, 2, 3, 4, 5, 6].map((i) => `sk-ant-oat-${i}`)
    const statuses = await Promise.all(tokens.map((token) => healthOf(url, token).then((response) => response.status)))
    assert.deepEqual(statuses, [200, 200, 200, 200, 200, 200])
  })
  assert.equal(peak(), 2)
})

test('GET /health that cannot get a check slot in time answers 503 without starting one', async () => {
  const { bin, started } = slowAuth(500)
  await withServer({ bin, healthWaitMs: 50 }, async (url) => {
    const tokens = [1, 2, 3, 4, 5, 6, 7, 8].map((i) => `fake-${i}`)
    const responses = await Promise.all(tokens.map((token) => healthOf(url, token)))
    assert.deepEqual(
      responses.map((response) => response.status),
      tokens.map(() => 503),
    )
    for (const response of responses) assert.deepEqual(await response.json(), { ok: false, logged_in: false })
    assert.equal(started(), 2)
    await new Promise((resolve) => setTimeout(resolve, 600))
    assert.equal((await healthOf(url, 'sk-ant-oat-later')).status, 200)
    assert.equal(started(), 3)
  })
})

test('asks Claude Code for partial events only when the job streams', () => {
  assert.ok(claudeArgs({ system: 's', model: 'opus', stream: true }).includes('--include-partial-messages'))
  assert.ok(!claudeArgs({ system: 's', model: 'opus' }).includes('--include-partial-messages'))
})

test('a streaming run sends each piece of the answer as it comes, then the result, as NDJSON', async () => {
  const { bin } = fakeClaude(`
process.stdin.resume();
process.stdin.on('end', () => {
  const args = process.argv.slice(2);
  const line = (o) => console.log(JSON.stringify(o));
  line({ type: 'system', subtype: 'init' });
  if (args.includes('--include-partial-messages')) {
    line({ type: 'stream_event', event: { type: 'content_block_delta', index: 0, delta: { type: 'input_json_delta', partial_json: '{"reply": "Ho' } } });
    line({ type: 'stream_event', event: { type: 'content_block_delta', index: 0, delta: { type: 'input_json_delta', partial_json: 'la"}' } } });
    line({ type: 'stream_event', event: { type: 'content_block_delta', index: 1, delta: { type: 'text_delta', text: 'ignored?' } } });
    line({ type: 'stream_event', event: { type: 'message_stop' } });
  }
  line({ type: 'result', subtype: 'success', is_error: false, structured_output: { reply: 'Hola' }, total_cost_usd: 0 });
});`)
  await withServer({ bin }, async (url) => {
    const response = await post(url, { system: 's', prompt: 'hi', schema: { type: 'object' }, stream: true })
    assert.equal(response.status, 200)
    assert.match(response.headers.get('content-type'), /application\/x-ndjson/)
    const lines = (await response.text())
      .trim()
      .split('\n')
      .map((l) => JSON.parse(l))
    assert.deepEqual(lines, [
      { type: 'delta', text: '{"reply": "Ho' },
      { type: 'delta', text: 'la"}' },
      { type: 'delta', text: 'ignored?' },
      { type: 'result', output: { reply: 'Hola' }, cost_usd: 0 },
    ])
  })
})

test('a streaming run that fails ends with an error line, without the prompt', async () => {
  const { bin } = fakeClaude(
    `process.stdin.resume(); process.stdin.on('end', () => { console.log(JSON.stringify({ type: 'result', subtype: 'error_during_execution', is_error: true })); process.exit(1); });`,
  )
  await withServer({ bin }, async (url) => {
    const response = await post(url, { system: 's', prompt: 'secret prompt', stream: true })
    const lines = (await response.text())
      .trim()
      .split('\n')
      .map((l) => JSON.parse(l))
    assert.equal(lines.at(-1).type, 'error')
    assert.match(lines.at(-1).error, /error_during_execution/)
    assert.ok(!JSON.stringify(lines).includes('secret prompt'))
  })
})
