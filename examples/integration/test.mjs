// node --test: the example against a small fake Fidus. No account and no network are needed.
import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:http'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { setTimeout as sleep } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'

const KEY = 'fidus_int_not-a-real-key'
const program = fileURLToPath(new URL('integration.mjs', import.meta.url))

const command = (id, name, quoted) => ({
  id,
  type: 'command',
  command: name,
  args: '',
  message_id: id.replace('evt_', 'msg_'),
  ...(quoted && { quoted: { by: 'other', text: quoted, files: [] } }),
})
const page = (events, cursor) => [200, { events, cursor }]
const sent = [200, { id: 'msg_reply', status: 'sent', reason: '', at: '2030-01-01T00:00:00Z' }]

// run starts the example against a fake Fidus. poll and send answer [status, body, headers], or nothing to leave
// the call waiting.
async function run(t, { poll, send = () => sent, manifest = () => [200, { status: 'approved' }] }) {
  const requests = []
  const server = createServer(async (req, res) => {
    let raw = ''
    for await (const chunk of req) raw += chunk
    const request = { call: `${req.method} ${req.url.replace('/integrations/v1', '')}`, headers: req.headers, at: performance.now() }
    request.body = raw ? JSON.parse(raw) : undefined
    requests.push(request)
    const answers = { 'PUT /manifest': manifest, 'POST /events/poll': poll, 'POST /messages': send }
    const answer = answers[request.call](request)
    if (!answer) return
    const [status, body, headers] = answer
    res.writeHead(status, { 'Content-Type': 'application/json', ...headers }).end(JSON.stringify(body))
  })
  await new Promise((done) => server.listen(0, '127.0.0.1', done))
  const dir = mkdtempSync(join(tmpdir(), 'example-'))
  writeFileSync(join(dir, 'key'), KEY + '\n')
  const child = spawn(process.execPath, [program], {
    env: { FIDUS_URL: `http://127.0.0.1:${server.address().port}`, FIDUS_KEY_FILE: join(dir, 'key') },
  })
  const out = { text: '' }
  child.stdout.on('data', (d) => (out.text += d))
  child.stderr.on('data', (d) => (out.text += d))
  const exited = new Promise((done) => child.on('exit', (code, signal) => done({ code, signal })))
  t.after(() => {
    child.kill('SIGKILL')
    server.closeAllConnections()
    server.close()
    rmSync(dir, { recursive: true })
  })
  const calls = (call) => requests.filter((r) => r.call === call)
  async function until(done) {
    for (let i = 0; !done(); i++) {
      assert.ok(i < 1500, `timed out; the example said:\n${out.text}`)
      await sleep(10)
    }
  }
  return { child, exited, calls, until, requests, out }
}

test('answers a repeated event once', async (t) => {
  const events = [command('evt_a', '!hello'), command('evt_b', '!count', 'a secret 👋')]
  const pages = [page(events, 'evt_b.2'), page(events, 'evt_b.3')]
  const { calls, until, out } = await run(t, { poll: () => pages.shift() })
  await until(() => calls('POST /events/poll').length === 3)

  const answers = calls('POST /messages')
  assert.deepEqual(
    answers.map((r) => [r.headers['idempotency-key'], r.body.reply_to, r.body.quote]),
    [
      ['evt_a', 'msg_a', true],
      ['evt_b', 'msg_b', true],
    ],
  )
  assert.match(answers[1].body.text, /\b10 characters/)
  assert.deepEqual(
    calls('POST /events/poll').map((r) => r.body.cursor),
    ['', 'evt_b.2', 'evt_b.3'],
  )
  assert.ok(!out.text.includes(KEY) && !out.text.includes('secret') && !out.text.includes(answers[0].body.text), out.text)
})

test('stops on 401', async (t) => {
  const refused = () => [401, { error: 'missing or invalid token' }]
  const { exited, requests, out } = await run(t, { manifest: refused, poll: refused })
  assert.deepEqual(await Promise.race([exited, sleep(5000, 'still running')]), { code: 1, signal: null })
  assert.equal(requests.length, 1)
  assert.match(out.text, /refused the key/)
  assert.ok(!out.text.includes(KEY))
})

test('waits after 429 and 503, moves on after 404, and keeps the cursor until then', async (t) => {
  // 404 is what Fidus answers for an event that a pause has dropped.
  const answers = [[404, { error: 'not found' }], [403, { error: 'the account is off or not connected', reason: 'source_off' }], [503, { error: 'x' }], sent]
  let limited = true
  const { calls, until, requests } = await run(t, {
    poll: ({ body }) => {
      if (limited) {
        limited = false
        return [429, { error: 'too many polls at once' }, { 'Retry-After': '2' }]
      }
      return body.cursor ? undefined : page([command('evt_a', '!hello'), command('evt_b', '!hello')], 'evt_b.2')
    },
    send: () => answers.shift(),
  })
  await until(() => calls('POST /events/poll').some((r) => r.body.cursor === 'evt_b.2'))

  assert.deepEqual(
    calls('POST /messages').map((r) => r.headers['idempotency-key']),
    ['evt_a', 'evt_b', 'evt_b', 'evt_b'],
  )
  // The time from each refusal to the next call: what Retry-After says, then doubling.
  const waited = (call, n, atLeast) => {
    const i = requests.indexOf(calls(call)[n])
    const gap = requests[i + 1].at - requests[i].at
    assert.ok(gap >= atLeast - 50, `${call} ${n}: waited ${gap} ms, wanted ${atLeast}`)
  }
  waited('POST /events/poll', 0, 2000)
  waited('POST /messages', 1, 2000)
  waited('POST /messages', 2, 4000)
})

test('SIGTERM during a send ends it, and the rest of the page is left', async (t) => {
  const events = [command('evt_a', '!hello'), command('evt_b', '!hello')]
  const { child, exited, calls, until, out } = await run(t, { poll: () => page(events, 'evt_b.2'), send: () => undefined })
  await until(() => calls('POST /messages').length === 1)
  child.kill('SIGTERM')
  assert.deepEqual(await Promise.race([exited, sleep(2000, 'still running')]), { code: 0, signal: null })
  assert.equal(calls('POST /messages').length, 1)
  assert.equal(calls('POST /events/poll').length, 1)
  assert.match(out.text, /Stopped\./)
})

test('SIGTERM ends a waiting poll', async (t) => {
  const { child, exited, calls, until } = await run(t, { poll: () => undefined })
  await until(() => calls('POST /events/poll').length === 1)
  child.kill('SIGTERM')
  assert.deepEqual(await Promise.race([exited, sleep(2000, 'still running')]), { code: 0, signal: null })
})
