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
  const server = createServer({ model: 'opus', timeoutMs: 5000, ...options })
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
