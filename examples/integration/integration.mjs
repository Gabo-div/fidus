// An example Fidus integration. It answers !hello with a greeting, and !count with the number of characters of
// the message you quote. It needs Node 22 or newer and nothing else. The API: ../../docs/integrations.md
import { readFileSync } from 'node:fs'
import { setTimeout as sleep } from 'node:timers/promises'

function stop(message) {
  console.error(message)
  process.exit(1)
}

const { FIDUS_URL, FIDUS_KEY_FILE } = process.env
if (!FIDUS_URL || !FIDUS_KEY_FILE) stop('Set FIDUS_URL and FIDUS_KEY_FILE.')
let key = ''
try {
  key = readFileSync(FIDUS_KEY_FILE, 'utf8').trim()
} catch (error) {
  stop(`Cannot read the key file: ${error.code}`)
}
// Checked here because fetch puts a header it cannot send into its error message.
if (!/^[!-~]+$/.test(key)) stop('The key file does not hold a key.')

const api = `${FIDUS_URL.replace(/\/+$/, '')}/integrations/v1`
const manifest = JSON.parse(readFileSync(new URL('manifest.json', import.meta.url), 'utf8'))

const stopping = new AbortController()
for (const signal of ['SIGINT', 'SIGTERM']) process.once(signal, () => stopping.abort())

// Later is a call to make again after a wait. seconds is what Fidus asked for, if it did.
class Later extends Error {
  constructor(message, seconds = 0) {
    super(message)
    this.seconds = seconds
  }
}

// call never logs what it sends or gets: it holds the key and people's messages.
async function call(method, path, { body, headers } = {}) {
  let response, answer
  try {
    response = await fetch(api + path, {
      method,
      headers: { Authorization: `Bearer ${key}`, 'Content-Type': 'application/json', ...headers },
      body: JSON.stringify(body),
      redirect: 'error',
      // Stopping ends any call, and the time limit one that hangs.
      signal: AbortSignal.any([stopping.signal, AbortSignal.timeout(40_000)]),
    })
    answer = await response.json()
  } catch (error) {
    if (!response) throw new Later(`${method} ${path}: no answer (${error.cause?.code ?? error.name})`)
    answer = {}
  }
  const { status } = response
  if (status === 401) stop('Fidus refused the key. Issue a new one in the app, put it in the key file and start again.')
  // A pause and an account that is off both end; the others are limits and passing faults.
  if (status === 429 || status >= 500 || ['paused', 'source_off'].includes(answer.reason)) {
    throw new Later(`${method} ${path}: ${status} ${answer.reason ?? ''}`.trim(), Number(response.headers.get('retry-after')) || 0)
  }
  return { status, answer }
}

async function declare() {
  const { status, answer } = await call('PUT', '/manifest', { body: manifest })
  if (status !== 200) stop(`Fidus did not take the manifest: ${status} ${answer.error ?? ''}`)
  if (answer.status !== 'approved') console.log(`The manifest is ${answer.status}: until you approve it in Fidus, the earlier one counts.`)
}

function replyTo({ command, quoted }) {
  if (command === '!hello') return 'Hello! I am an example integration.'
  if (command !== '!count') return
  const text = quoted?.text
  return text ? `That message has ${[...text].length} characters.` : 'Quote a message that has text, then send !count.'
}

// The events already answered. An event comes again until its page is acknowledged.
const handled = new Set()

async function handle(event) {
  if (event.type === 'gap') return console.log('Some events were lost before they were read.')
  if (handled.has(event.id)) return
  const text = event.type === 'command' && replyTo(event)
  if (text) {
    // The event's id as the key, and the same text every time: however often this runs, even after a restart,
    // Fidus sends one message.
    const { status, answer } = await call('POST', '/messages', {
      headers: { 'Idempotency-Key': event.id },
      body: { reply_to: event.message_id, quote: true, text },
    })
    // "unknown" may have been sent, so it is left alone; "queued" and "sending" are still on their way. A refusal
    // here (too late, no longer granted, the event gone) would be refused again.
    console.log(`${event.id}: ${status} ${answer.status ?? answer.reason ?? ''} ${answer.status ? answer.reason : ''}`.trim())
  }
  handled.add(event.id)
  // A set keeps the order of arrival, so the first is the oldest.
  if (handled.size > 1000) handled.delete(handled.values().next().value)
}

async function run() {
  let cursor = ''
  let declared = false
  let backoff = 1
  while (!stopping.signal.aborted) {
    try {
      if (!declared) await declare()
      declared = true
      const { status, answer } = await call('POST', '/events/poll', { body: { cursor, wait: 25 } })
      if (status !== 200 || !answer.events) throw new Later(`the poll answered ${status}; is FIDUS_URL right?`)
      for (const event of answer.events) await handle(event)
      // Sent with the next poll, it tells Fidus this page is done. Moved on only now, so nothing is skipped.
      cursor = answer.cursor
      backoff = 1
    } catch (error) {
      if (stopping.signal.aborted) break
      if (!(error instanceof Later)) throw error
      const seconds = Math.max(backoff, error.seconds)
      console.log(`${error.message}; trying again in ${seconds} s`)
      await sleep(seconds * 1000, null, { signal: stopping.signal }).catch(() => {})
      backoff = Math.min(backoff * 2, 60)
    }
  }
  console.log('Stopped.')
}

await run()
