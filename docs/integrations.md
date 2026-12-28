# Writing an integration

This is the reference for a program that uses Fidus. A small working one is in [`examples/integration`](../examples/integration).

## What an integration is

Fidus is a personal assistant that a person runs for themselves. It is linked to their WhatsApp and Telegram accounts. That person is called **the owner** here. Often that is you.

An integration is a program that uses those accounts through Fidus, over HTTP. It gets only what the owner grants it: the accounts, the chats and the permissions. It has its own key.

It is not part of Fidus. Fidus does not start it, host it or run its code. It does not log in to WhatsApp or Telegram, and it never sees their sessions. It cannot read the owner's tasks, memory or agents.

What it sends from a linked account is sent in the owner's name. With its [own bot account](#its-own-bot-account) it speaks as itself.

## Create one and get its key

1. Start Fidus with `ASSISTANT_INTEGRATIONS=true`. It is off by default.
2. In the app, open **Integrations** and press **New integration**.
3. Paste the program's [manifest](#the-manifest), or fill in the fields.
4. Choose an account, its chats and what the program may do there. You can add more accounts later.
5. Enter a code from your authenticator app.
6. Copy the key. It starts with `fidus_int_` and is shown only once.

If a key is lost, open the integration and press **New key**. The old one can end at once, or work for 1 or 24 hours more.

## A first call

The API lives under `/integrations/v1` on the address you open Fidus at. Every call carries the key as a bearer token. Requests and answers are JSON, apart from file bytes. Times are in UTC (RFC 3339).

Save the key in a file named `fidus.key`. Then:

```sh
URL=http://127.0.0.1:8090/integrations/v1
(umask 077; printf 'Authorization: Bearer %s\n' "$(cat fidus.key)" > fidus.header)
curl -sS -H @fidus.header "$URL/me"
```

The header goes in a file so that the key is not in the command line, where other users could see it.

`GET /me` says who you are and what you may do:

```json
{
  "name": "Docs",
  "paused": false,
  "pause_reason": "",
  "change_pending": false,
  "max_file_bytes": 16777216,
  "limits": { "per_minute": 20, "per_day": 500, "per_chat_minute": 10, "new_chats_per_hour": 5 },
  "grants": [
    {
      "source_id": "src_nxbd…",
      "account": "Test account",
      "kind": "telegram",
      "all_chats": false,
      "chats": 1,
      "capabilities": ["events.commands", "events.mine", "history.read", "media.read", "own.edit", "react", "send.media", "send.reply", "send.start"],
      "commands_from": "owner",
      "ask_first": true,
      "file_kinds": ["image", "document"]
    }
  ]
}
```

- A grant is what you may do on one account. `kind` is `whatsapp`, `telegram` or `telegram_bot`.
- `capabilities` are the ones that work now: granted by the owner and asked for in the approved manifest.
- `chats` counts the chosen chats. It is 0 when `all_chats` is true.
- `file_kinds` are the kinds of file the account can send.
- `change_pending` says that a new [manifest](#the-manifest) waits for the owner.

Ids (`src_`, `chat_`, `user_`, `evt_`, `msg_`, `file_`, `conf_`) mean nothing outside your integration. Keep them as they are.

## The manifest

The manifest says what the program is and what it asks for:

```json
{
  "name": "Example",
  "description": "Greets you, and counts the characters of a message you quote.",
  "commands": [
    { "name": "!hello", "help": "Say hello" },
    { "name": "!count", "help": "Count the characters of the message you quote" }
  ],
  "capabilities": ["events.commands", "send.reply"]
}
```

- `description`: up to 500 characters.
- `commands`: up to 20. A name is `!`, `/`, `#` or `.`, then a lowercase letter, then up to 31 of `a-z`, `0-9`, `_`, `+` or `-`. `help` is up to 120 characters.
- `capabilities`: at least one. `events.commands` goes with commands: one needs the other.
- `name` is for the person who pastes it. The server ignores it after that.
- No other field, and no invisible characters.

A program can declare its manifest on every start:

```sh
curl -sS -H @fidus.header -X PUT "$URL/manifest" -d @manifest.json
```

`PUT /manifest` answers `{"status": "..."}`:

| `status`   | Meaning                                                                       |
| ---------- | ----------------------------------------------------------------------------- |
| `approved` | It is the manifest in use.                                                    |
| `pending`  | It differs. The owner is asked in the app. Until then the earlier one counts. |
| `rejected` | The owner already refused this one.                                           |

It can change 10 times an hour at most.

## Capabilities

| Capability        | The program may                                         |
| ----------------- | ------------------------------------------------------- |
| `events.commands` | receive the messages that are one of its commands       |
| `events.mine`     | receive everything the owner writes in the chosen chats |
| `events.messages` | receive everything anyone writes there                  |
| `media.read`      | download the files of messages it received              |
| `history.read`    | read older messages of a chosen chat                    |
| `send.reply`      | answer a message it received, within 10 minutes         |
| `send.start`      | write to a chosen chat at any time                      |
| `send.media`      | send files                                              |
| `react`           | react to messages it received                           |
| `own.edit`        | edit or delete what it sent                             |
| `identity.read`   | see the phone numbers and usernames of people           |

`send.media` needs `send.reply` or `send.start`. `send.reply`, `react` and `media.read` need one of the three `events.` ones.

Without `identity.read`, names come with numbers and usernames taken out, and a mentioned number reads `@Unknown`. The text people write and the names of their files are not changed.

### Who may use commands

The owner chooses this for each account. `commands_from` in `/me` says which:

- `owner`: only the owner. This is the default.
- `people`: the owner and the people they choose.
- `anyone`: anyone in the chosen chats.

Two integrations cannot have the same command in the same chat.

## Receiving

Fidus keeps what you may receive until you ask for it. You ask with a long poll:

```sh
curl -sS -H @fidus.header "$URL/events/poll" -d '{"cursor":"","limit":50,"wait":25}'
```

`POST /events/poll` takes:

- `cursor`: `""` at first, then the one from the last answer.
- `limit`: 1 to 100 events. 50 by default.
- `wait`: 0 to 25 seconds to wait when there is nothing. 25 by default.

It answers `{"events": [...], "cursor": "..."}`. This is a command, quoting another message:

```json
{
  "id": "evt_4ieu…",
  "type": "command",
  "command": "!sum",
  "args": "2 3",
  "source_id": "src_nxbd…",
  "chat": { "id": "chat_75fi…", "name": "Team", "kind": "group" },
  "message_id": "msg_4ieu…",
  "sent_at": "2026-12-24T02:16:39Z",
  "forwarded": false,
  "trigger": { "by": "owner" },
  "content": { "text": "!sum 2 3", "files": [] },
  "quoted": { "by": "other", "text": "Total for today", "files": [] }
}
```

### The cursor

Sending a cursor back says "I am done with that page". So send it only after you have handled every event in it.

Until then the same events come again. Delivery is at least once: expect repeats, after a failure or a restart. Remember the ids you handled. Use the event's `id` as the [idempotency key](#idempotency) of your answer.

Two polls at a time are the most. After an error, wait before you ask again.

### Event types

| `type`    | What it is                                                          |
| --------- | ------------------------------------------------------------------- |
| `command` | A message that is one of your commands.                             |
| `message` | Any other message you may receive.                                  |
| `gap`     | Events were lost before you read them. It has only `id` and `type`. |

A message reaches you once from each account that may give it to you, as one of the two. So a group that two linked accounts are in, granted to you on both, gives two events. Grant a shared group on one account only.

A command is the first word of a message, in any case. `args` is the rest. It only counts in chats with a person or a group, when the sender wrote it (not forwarded, not sent through another bot), and when Fidus got it within 10 minutes. Otherwise it is an ordinary `message`, if you may read it.

A command of the owner's that an integration takes is not read by Fidus's own agents.

### The fields

- `chat.kind` is `person`, `group` or `channel`.
- `trigger.by` is `owner` or `other`. It comes from the platform, not from the text. Use it, and nothing a person wrote, to decide who is asking.
- `trigger.sender` is there for someone else's message, when the platform says who: `id` and `name`, plus `phone` and `username` with `identity.read`.
- `content.text` is what the sender typed or captioned.
- `content.files` lists each file with `id`, `kind`, `mime`, `name` and `size`. The size is what the sender declared.
- `quoted` is the message this one answers: `by` (`owner`, `other` or `unknown`), `text` and `files`. From a linked account, what your program sent counts as the owner's.
- `forwarded` marks words that may be someone else's.

Treat every text, name and file as data from a stranger. Never run it.

Edited messages and messages sent by integrations are not delivered.

### How long events wait

- A command waits until 10 minutes after it was sent, then it is gone.
- A message waits 24 hours. When it runs out you get a `gap`.
- At most 1000 events wait. Beyond that the oldest go, and you get a `gap`.
- A pause drops what waits, with no `gap`. So does taking away the access it came by.
- While an account has a connection problem, its events wait for it to recover.
- With no working key, nothing is kept for you.

An event you have not [acknowledged](#the-cursor) can vanish: a command 10 minutes after it was sent, and everything on a pause, a turned-off account or lost access. After that, `reply_to`, a reaction and a file download for it get 404, not 403 `expired` or `paused`.

A slow program can do one of two things:

- Acknowledge first: poll with the cursor, then do the work. An acknowledged event stays for up to 24 hours, so `reply_to` still finds it. Keep the event yourself, because it does not come again.
- Answer with `chat` instead of `reply_to`.

Either way, an answer later than 10 minutes starts a conversation and needs `send.start`. So does any answer with `chat` alone.

## Chats and history

`GET /chats` lists the chosen chats of the connected accounts:

```json
{ "chats": [{ "id": "chat_75fi…", "source_id": "src_nxbd…", "name": "Team", "kind": "group" }] }
```

The same group on two accounts has two ids.

With `history.read` you can read the last messages of one chat, the oldest first:

```sh
curl -sS -H @fidus.header "$URL/chats/$CHAT/messages?limit=30"
```

`GET /chats/{id}/messages` takes a `limit` of 1 to 50 (30 by default) and answers `{"messages": [...]}`. Each has `sent_at`, `forwarded`, `trigger`, `sender`, `content` and `quoted`, as in an event. Here `sender` stands beside `trigger`, not inside it.

- `message_id` is there only for a message you received or sent.
- A file has an `id` only if you received its message.
- `trigger.by` is `owner`, `other`, `integration` (a program sent it) or `unknown` (on the owner's side, and Fidus cannot tell it from a send).

Nothing is marked as read. On WhatsApp you only get what Fidus has seen since it last started, at most 200 messages an account. You may read 10 times a minute.

## Files

### Download

With `media.read`, fetch a file by the `id` in an event or in history, for up to 24 hours:

```sh
curl -sS -H @fidus.header -o notes.pdf "$URL/files/$FILE"
```

`GET /files/{id}` answers the bytes. Files over 16 MiB are refused. A platform may stop keeping a file, and then you get 410.

### Upload

To send a file, upload it first. The body is the file itself:

```sh
curl -sS -H @fidus.header -H 'Content-Type: application/pdf' \
  --data-binary @report.pdf "$URL/files?name=report.pdf"
```

`POST /files` answers 201:

```json
{ "id": "file_4uex…", "size": 17, "expires_at": "2026-12-24T02:26:50Z" }
```

Then send a message that names it, with its `kind`:

```sh
curl -sS -H @fidus.header -H 'Idempotency-Key: report-1' "$URL/messages" \
  -d "{\"reply_to\":\"$MESSAGE\",\"file\":\"$FILE\",\"kind\":\"document\",\"text\":\"The report\"}"
```

- `kind` is `image`, `video`, `document` or one of the other kinds `/me` lists for that account.
- `text` is the caption. Some kinds take none: send it as its own message.
- `seconds`, `width` and `height` are optional facts about audio and video.
- A file stays 10 minutes, in memory, and is used by one message. If that message fails, upload it again and send it with a new key.
- Two uploads can wait at a time. The files Fidus holds for you add up to 32 MiB at most.

## Sending

```sh
curl -sS -H @fidus.header -H 'Idempotency-Key: sum-1' "$URL/messages" \
  -d "{\"reply_to\":\"$MESSAGE\",\"quote\":true,\"text\":\"5\"}"
```

`POST /messages` takes:

| Field      | Meaning                                                              |
| ---------- | -------------------------------------------------------------------- |
| `reply_to` | The `message_id` or `id` of an event you are answering.              |
| `chat`     | A chat id. Needed without `reply_to`. With it, it must be that chat. |
| `quote`    | Show it as a reply to that message.                                  |
| `text`     | Up to 4096 characters. A message needs a `text` or a `file`.         |
| `file`     | An uploaded file, with its `kind` (see above).                       |

A reply within 10 minutes of the message needs `send.reply`. Anything else starts a conversation and needs `send.start`: a message to a `chat`, or a later answer. A later answer without it gets 403 `expired`. A file also needs `send.media`.

The answer waits up to 20 seconds for the platform:

```json
{ "id": "msg_supc…", "status": "sent", "reason": "", "at": "2026-12-24T02:16:50Z" }
```

`GET /messages/{id}` answers the same, later:

```sh
curl -sS -H @fidus.header "$URL/messages/$SENT"
```

| `status`           | Meaning                                                  |
| ------------------ | -------------------------------------------------------- |
| `waiting_approval` | The owner has to say yes first. The call answered 202.   |
| `queued`           | It waits for its turn. Each account sends one at a time. |
| `sending`          | It is on its way. Ask again later.                       |
| `sent`             | The platform took it.                                    |
| `failed`           | It was not sent. `reason` says why.                      |
| `unknown`          | It may or may not have been sent.                        |

`reason` is a sentence for people. Do not build on its words.

### Idempotency

Every send needs an `Idempotency-Key` header: 1 to 100 visible ASCII characters.

The same key with the same body does not send again. It answers with that message as it is now. So you can repeat a call that got no answer. The same key with another body gets 409. A call that was refused with an error does not use up its key. Keys are remembered for 30 days.

A message that is `failed` keeps its key: the same call answers `failed` again. To try again, use a new key.

The file's id is part of the request. So a new upload sent with the old key gets 409. A 409 means that key already has a message. Repeat the first request as it was to see that message, or leave it. Do not send with a new key: it could send twice.

### When the status is `unknown`

The platform did not answer. Fidus never sends it again by itself.

Do not send it again with a new key, unless a double message would be harmless. Ask `GET /messages/{id}` later: it turns to `sent` if the message shows up. If it matters, tell a person.

### Waiting for the owner

For each account the owner has the switch **Ask me before it starts a conversation** (**Ask me first** here), on by default (`ask_first` in `/me`). With it, a message that starts a conversation waits in the app until the owner sends or refuses it. Replies within 10 minutes do not wait.

The owner has 10 minutes. Then `status` is `sent` or `failed`. Ask with `GET /messages/{id}`.

A message that would wait is refused (422) if it has characters nobody can see.

Five requests can wait at a time. Three refusals in a row pause the integration. What waits is lost if Fidus restarts.

## Reactions and your own messages

React to a message you received in the last 24 hours, with one emoji. `""` takes it away:

```sh
curl -sS -H @fidus.header -X PUT "$URL/messages/$MESSAGE/reaction" -d '{"emoji":"👍"}'
```

With `own.edit`, change or remove what you sent. Use the `id` that the send answered:

```sh
curl -sS -H @fidus.header -X PATCH "$URL/messages/$SENT" -d '{"text":"five"}'
curl -sS -H @fidus.header -X DELETE "$URL/messages/$SENT"
```

`PUT /messages/{id}/reaction`, `PATCH /messages/{id}` and `DELETE /messages/{id}` answer 204 with no body.

- Editing or deleting gets 404 unless the message is `sent` and the platform confirmed which one it is.
- Platforms have time limits. WhatsApp edits a text for 15 minutes, never a caption, and deletes for 59 hours. A Telegram bot cannot delete after two days.
- With **Ask me first** on, a message the owner approved cannot be edited, and a reply only for 10 minutes.

## Confirmations

A program may want to do something outside Fidus: restart a server, delete a file, pay. It can ask the owner first.

Use it for actions that are hard to undo. Do not use it for messages: those have their own wait. Fidus only brings you the answer. Your program has to obey it.

```sh
curl -sS -H @fidus.header "$URL/confirmations" -d '{"description":"Restart the web server"}'
curl -sS -H @fidus.header "$URL/confirmations/$CONFIRMATION?wait=25"
```

`POST /confirmations` takes a `description` of up to 500 characters and answers 201:

```json
{ "id": "conf_257r…", "status": "waiting", "description": "Restart the web server", "expires_at": "2026-12-24T02:27:03Z" }
```

`GET /confirmations/{id}` answers the same. With `wait` (0 to 25 seconds) it answers as soon as the owner does.

| `status`   | Meaning                                                               |
| ---------- | --------------------------------------------------------------------- |
| `waiting`  | No answer yet.                                                        |
| `approved` | Yes. You are told this once: do it now, once.                         |
| `used`     | It was approved, and you were already told.                           |
| `rejected` | No.                                                                   |
| `expired`  | Too late, or no longer allowed (a pause, a revoked key, less access). |

Do nothing unless you read `approved`. The owner's answer and your reading of it both have to happen before `expires_at`, 10 minutes after you asked. Approving gives no extra time, so keep reading with `wait=25`. If your key is revoked while a read waits, it answers 401 and not a status.

You need access to at least one account. Five requests can wait at a time, 30 can be asked in an hour, and two reads can wait at once.

## Its own bot account

An integration can have a Telegram bot of its own. The owner makes one with @BotFather, gives its token to the integration in the app, and presses Start from their own Telegram account. That account is who the bot takes as the owner. The bot then answers `Connected. You can write to me here.`, or only `Connected.` if your program receives no messages or commands from them. Fidus sends that itself, and it is not in your limits. The start code is not delivered to you.

The API is the same. The bot shows in `/me` as a grant of kind `telegram_bot`. These things differ:

- It has no `all_chats`. The owner picks among the chats that wrote to the bot or added it. Until then nothing from them reaches you, and nothing is kept.
- It has no history.
- A message to the owner never waits for approval.
- A command written `/ping@yourbot` arrives as `/ping`.
- Telegram shows a bot almost nothing of a group while its privacy is on. Send @BotFather `/setprivacy`, choose the bot and **Disable**, before adding it to the group. If it is there already, remove it and add it again. With privacy on, a bot sees nobody writing, so Fidus may pause it after 20 of its messages.
- A group that Telegram turns into a supergroup counts as a new chat.
- One integration cannot receive one group through both its bot and a linked Telegram account. The owner chooses one. A linked account with every chat covers all its groups.
- Two integrations cannot have the same command in one group, one through its bot and one through a linked account.
- The owner may write your bot's command in a group that their linked account is in too. Only your bot delivers it. The linked account gives no event for it, and Fidus's agents do not read it.
- The owner's private chat with your bot is never delivered through their linked account, and Fidus's agents never read it.

## Limits and pauses

### Limits

`limits` in `/me` shows yours. The owner can change them.

| Limit                                  | Default | Highest |
| -------------------------------------- | ------- | ------- |
| Sends per minute (`per_minute`)        | 20      | 60      |
| Sends to one chat per minute           | 10      | 30      |
| Sends in 24 hours                      | 500     | 5000    |
| New chats you write to first, per hour | 5       | 20      |

Also, fixed:

- All integrations together send at most 30 a minute from one account.
- Reactions, edits and deletions share a count, as high as `per_minute`.
- 120 calls a minute.
- Two file transfers at a time (four for all integrations).
- JSON bodies up to 1 MiB, files up to 16 MiB.

### Pauses

The owner can pause one integration or all of them. Fidus pauses one that looks broken:

- it sent 20 messages to one chat with nobody writing there;
- the platform refused 10 of its sends in a row;
- it asked 20 times in 10 minutes for what it was not granted;
- the owner refused three of its requests in a row.

While paused, `/me` says `paused` and `pause_reason`. A poll answers with no events. Sending, uploading, chats, history and confirmations get 403 `paused`, but a `reply_to` for an event that was dropped gets 404. What waited is dropped, and what is written during a pause is never delivered. Only the owner resumes it, so wait.

## Errors

An error answer is `{"error": "..."}`. Refusals also carry a `reason`.

| Status | Meaning                                                                                         | What to do                                      |
| ------ | ----------------------------------------------------------------------------------------------- | ----------------------------------------------- |
| 400    | Bad JSON, an unknown field, or a number out of range.                                           | Fix the request.                                |
| 401    | The key is missing, wrong, revoked or expired.                                                  | Stop. Get a new key.                            |
| 403    | Not allowed. See `reason`.                                                                      | See below.                                      |
| 404    | No such thing, not yours, or an event that is gone. Also every path while integrations are off. | Do not repeat it.                               |
| 405    | Wrong method. `Allow` says which.                                                               | Fix the request.                                |
| 409    | The idempotency key already has a message, from another request.                                | Not a new key. See [Idempotency](#idempotency). |
| 410    | The file is no longer available.                                                                | Do not repeat it.                               |
| 413    | The body or the file is too large.                                                              | Send less.                                      |
| 422    | It was read but cannot be done. `error` says why.                                               | Fix the request.                                |
| 429    | Too many.                                                                                       | Wait, as long as `Retry-After` says.            |
| 500    | A fault in Fidus.                                                                               | Wait and try again.                             |
| 502    | The platform refused it, could not be read, or did not answer.                                  | It may have happened: check first.              |
| 503    | The account is not connected, or nothing could be sent.                                         | Wait and try again.                             |

Not every 429 has `Retry-After`. Wait anyway, longer each time.

| `reason`           | Status | Meaning                                             |
| ------------------ | ------ | --------------------------------------------------- |
| `paused`           | 403    | The integration is paused.                          |
| `source_off`       | 403    | The account is off or not connected.                |
| `chat_not_granted` | 403    | No access to that chat.                             |
| `capability`       | 403    | No permission for that.                             |
| `expired`          | 403    | Too late to reply.                                  |
| `approval`         | 403    | It would need the owner's yes, which it cannot get. |
| `rate`             | 429    | Too many in a minute, or in an hour.                |
| `daily`            | 429    | The limit for 24 hours is reached.                  |
| `source_rate`      | 429    | The account reached its limit for a minute.         |
| `new_chats`        | 429    | Too many new chats in an hour.                      |
| `approvals`        | 429    | Too many requests already wait for the owner.       |

## Running one safely

- Keep the key in a file that only your program can read. Keep it out of your code, your repository, command lines, environment variables and logs.
- Fidus speaks plain HTTP. On the same machine use `127.0.0.1`. From another one, use HTTPS (for example `tailscale serve`, or a reverse proxy) or a private network. Never send the key over plain HTTP across a network you do not control.
- Ask for the least you need. Choose few chats.
- Do not log message text.

**What a stolen key can do.** Everything the program can. It can receive its events, and so take them from your program. It can read the history and files it was granted. It can send as you, within the limits. It cannot reach other chats, give itself more access, approve its own requests or sign in to the app.

**To stop it,** open the integration and press **Revoke all keys**. They stop working at once. A poll that is already waiting gets nothing, and ends with 401 within 25 seconds. Pausing also stops the program at once.
