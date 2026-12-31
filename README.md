<p align="center">
  <img src="docs/cover.svg" alt="Fidus: reads your messages, suggests what to do, and its agents never send" width="100%">
</p>

<p align="center">
  <b>A self-hosted personal assistant</b> that reads your chats, email and work tools, turns what matters into tasks and memory facts, and waits for you to review them.<br>
  Fidus and its agents only read: they never send, delete or mark anything as read in your accounts. Only an integration you create can send, within what you allow, and integrations are off by default.
</p>

<p align="center">
  <a href="#how-it-works">How it works</a> ·
  <a href="#sources">Sources</a> ·
  <a href="#what-it-does">What it does</a> ·
  <a href="#running-it-with-docker-compose">Run it</a> ·
  <a href="#developing-fidus">Develop</a>
</p>

Everything runs in one Docker container on your own machine: a Go service with its web app, a runner for Claude Code, and a small program that transcribes voice notes. The only data that leaves it goes to the model providers you configure as agents (for example OpenRouter for personal sources and Claude for work ones) and to the integrations you create, which receive the messages you granted them.

## How it works

```mermaid
flowchart LR
    S["Sources<br/>chats, email, work tools, any API"] -->|read only| I["Ingest<br/>filters chats, drops repeats,<br/>reads pictures, voice and PDFs"]
    I -->|"fenced as untrusted"| A["Agents<br/>each source routed to its own"]
    A -->|suggestions| G{"Guards"}
    G -->|pass| R["To review<br/>tasks, updates, facts"]
    G -->|drop| X["Discarded"]
    R --> Y(("You"))
    Y -->|accept| B["Board and memory"]
    B --> O["Your Telegram bot<br/>summaries and reminders"]
```

Nothing an agent writes is trusted: every suggestion passes the guards and stays *To review* or *proposed* until you act. Another person can never close, postpone, rename or reassign a task.

## Sources

| Source | What it reads | How it connects |
|---|---|---|
| **WhatsApp** | Your chats and groups | Linked device, QR code |
| **Telegram** | Your chats, groups and channels | Your account: phone and code, or a QR code, then the 2FA password |
| **Gmail** | Inbox without Promotions and Social, plus Sent | Google sign-in, `gmail.readonly` only |
| **GitHub** | Notifications: issues, pull requests, reviews | Classic token |
| **Jira** | Issues you are assigned, report or watch | API token |
| **Bitbucket** | Pull requests you wrote or review | Scoped API token |
| **Slack** | Your DMs, groups and channels | User token of an app made from the manifest Fidus shows |
| **Discord** | The channels your own bot can see | Bot token |
| **API or feed** | RSS, Atom, JSON Feed, or any request you write | Any method, headers and body; a JavaScript transform runs isolated; a Test button shows the answer and its time |

Each source has its own agent, read interval, chat filter and instructions. Areas belong to agents: each agent files suggestions under its own areas and only sees the hand-made tasks and facts in them or with no area.

## What it does

- **One container, one port:** the Go binary serves the API under `/api/` and the built React app for everything else.
- **Built in, no Notion:** a kanban board (To review, To do, In progress, Waiting, Probably done, Done) and the memory, both stored in SQLite.
- **Sign-in:** one owner account, password (Argon2id) plus an authenticator code (TOTP). Codes can't be reused, logins are rate limited, and sessions live in an `HttpOnly`, `SameSite=Strict` cookie.
- **Hardening:**
  - cross-origin writes are rejected;
  - a strict Content-Security-Policy;
  - secrets at rest are encrypted with `ASSISTANT_SECRET_KEY`;
  - the container is read-only, non-root and has no capabilities;
  - Claude Code and the voice note transcriber, which read untrusted text and audio, run confined (Landlock): they can't open the database, the sessions or the server's secrets, and the transcriber has no network.
- **Agents and their prompts:** any OpenAI-compatible API (OpenRouter, Ollama…) or Claude Code through the runner Fidus brings. Each agent can carry its own instructions, or its own system prompt and context template built from placeholders.
- **What the agents read:** replies come with the message they answer. Pictures are described by the source's own agent, voice notes are transcribed on your machine by [tinyasr](https://github.com/dkaraush/tinyasr) (Spanish, English, Italian and Portuguese, also mixed in one note; one in another language is marked as not transcribed), and PDFs (from chats and Gmail attachments) are read as text. All of it is as untrusted as the messages.
- **Updates and Probably done:** news about an open task is added to it as a note with the messages behind it. When the messages show a task was finished (you said so, or a real notification such as a merged pull request), it moves to *Probably done*; only you move it to Done, or back with *Not yet*. When the messages show a deadline moved, the agent proposes the new date and the task shows it with *Use this date* and *Keep current*. Agents never change a task's title, date or status otherwise.
- **Skipping review (optional):** every agent rates how sure it is of each task. Click *Review* in Flow to send tasks at or above a confidence you choose (50–100%) straight to To do, marked *Added automatically*. It's off by default. Facts, updates and new dates always wait for you. The confidence is the agent's own guess, so a sender can try to talk it up; you can still dismiss such a task until you move or edit it, and your bot tells you each time one is added.
- **Repeating tasks:** give a task with a date a repeat (every day, week, month or year). When you move it to Done, the next one appears in To do with the next date, skipping dates that already passed. A monthly task on the 31st lands on the last day of shorter months and goes back to the 31st after. Only you set a repeat; agents can't.
- **Snooze:** open a suggestion or a task and press *Snooze* to hide it until later today, tomorrow, next week or a date you pick. It disappears from the board, the Telegram summary and reminders, and comes back on its own with an alert; *Snoozed* on the board lists what's sleeping. Moving it, accepting it, or an agent reading that it's done wakes it early.
- **Learning from dismissals:** each proposal you dismiss is remembered by the agent that made it, and *Say why* adds a reason (not mine, not worth a task, already done, already a task) and a note. With every read the agent sees its latest 15 dismissals and avoids proposing the same kind of thing. The agent's page lists what it learned, and *Forget* drops a mistake.
- **Modes:** situations you switch on and off (a support rotation, exam week, a trip). While one is on, its text goes to every agent, or only to the agent you chose. Switch them in the app or with `/modes` in your bot.
- **Memory compaction:** once a day, when an agent's confirmed facts pass 6,000 characters, it proposes merging facts that repeat each other. A merge must keep every number and quoted name; confirming it replaces the originals.
- **Chat:** talk to any agent from the app; conversations are saved. It sees only its own sources and areas, can look up tasks, memory and the messages its sources read (kept encrypted for 30 days by default, set per source, always citing the source and a link or id to the original), and proposes changes (create, edit, move, close, delete tasks, accept proposals or new dates, add facts) that wait for your *Apply*.
- **Alerts:** with the app open, new proposals show a notice and, if you turn them on, a desktop notification; the tab title counts what waits for you.
- **MCP for outside agents:** Claude Code, a desktop assistant or an editor's agent can read your tasks, memory, sources, agents, modes, history and health through MCP at `/mcp`, with a token you create on the Access page. It only reads. A token sees everything or one agent's lane.
- **Outputs:** your own Telegram bot gets the scheduled summary, alerts when a source breaks, reminders two hours before a deadline and each new proposal with Accept/Discard buttons. It answers `/status`, `/run`, `/allow`, `/modes` and `/help`, and asks Done/Not yet for tasks that are probably done.

## Running it with Docker Compose

1. Copy `.env.example` to `.env` and set `ASSISTANT_SECRET_KEY` (`openssl rand -base64 32`). Keep a copy somewhere safe: without it, stored secrets can't be read. For Gmail also set `ASSISTANT_PUBLIC_URL`, `GOOGLE_CLIENT_ID` and `GOOGLE_CLIENT_SECRET` (redirect URI `<ASSISTANT_PUBLIC_URL>/api/oauth/google/callback`); for Telegram sources, `TELEGRAM_APP_ID` and `TELEGRAM_APP_HASH` from my.telegram.org. `ASSISTANT_INTEGRATIONS=true` turns on `/integrations/v1` for outside programs (off by default). You create each one on the Integrations page, where you choose its account, chats and permissions and get its key once; creating it or giving it more access than it had asks for a code from your authenticator app. With that key a program receives the messages you allowed it, and their files if you allowed that. Where you allowed it to write, it can reply, start conversations, send files (the kinds `/me` lists), react, and edit or delete what it sent, only in the chats you chose and within its limits. While it has to ask you before starting a conversation, which is the default, such a message waits on the Integrations page, with its full text and file, until you send or refuse it there, for up to 10 minutes. With the permission to reply, an answer to a message from the last 10 minutes does not wait. At most five requests of one program wait at a time, the files Fidus holds for it add up to 32 MiB at most, and three refusals in a row pause it. While it has to ask first, it cannot edit a message you approved, and can edit a reply only for 10 minutes. A program allowed to read history can read the recent messages of a chat it may read, without marking anything as read; a message on your side that Fidus cannot tell from one of its sends is marked `unknown` there. A program that acts outside Fidus can also ask for a confirmation: you read what it says it will do and approve or refuse it in the app, never from a chat. To write a program of your own, read [the reference](docs/integrations.md) and [the small example](examples/integration/README.md).

   An integration may also have a Telegram bot of its own, so that it speaks as itself instead of as you. Make one with @BotFather, give its token to the integration in the app and enter a code, then open *Connect yourself* and press Start from your own Telegram account: that account is who the bot takes as you, and until then it answers no one. People and groups that write to the bot, or add it, are listed under the integration's permissions and get nothing, and nothing they write is kept, until you choose them. A bot has no *every chat* choice and reads no older messages. A group that Telegram turns into a supergroup counts as a new one, so choose it again. Telegram shows a bot almost nothing of a group until its privacy is off: send @BotFather `/setprivacy`, choose the bot and *Disable* before adding it to the group, or remove it and add it again. With *Ask me before it starts a conversation* on, a message the bot starts to you does not wait. A bot serves one integration and nothing else: not an output, and not a second integration. It is not one of your sources, your agents never read it, and removing it makes Fidus forget its token, its chats and the access on it.
2. Run `docker compose up -d --build`. The first build downloads the voice note models (about 40 MB) and checks them. Confining Claude Code and the transcriber needs Linux 5.13 or newer with Landlock; without it neither runs, and the log says so.

   Coming from a version with separate `assistant`, `claude` and `whisper` containers: add `--remove-orphans` once, so they are removed. Your data stays in the same volume. Agents keep the address they have, `ASSISTANT_WHISPER_URL` is no longer used, and `docker volume rm n8n_whisper-models` frees the old model.
3. Run `docker compose run --rm -it fidus owner` to create the owner. It asks for a username and a password (at least 12 characters, checked before you repeat it), draws a QR code for your authenticator app and saves the account only once you type a valid code from the app. If an owner already exists it warns you and changes nothing unless you type `yes`; replacing it signs out every session, unlinks every output and revokes every MCP token and integration key.
4. Open `http://127.0.0.1:8090`, or publish it on the tailnet with `tailscale serve --bg 8090`. Session cookies are `Secure`, so outside `localhost` use HTTPS.
5. In the app, add your agents (an OpenAI-compatible API such as OpenRouter, and Claude Code with a token from `claude setup-token` pasted in its form), give each its areas, add your sources and route each to its agent, then add your bot under Outputs and press Start.

To bring tasks and memory from an old Notion setup: `docker compose run --rm -it fidus import-notion <tasks data source ID> <memory data source ID>`. It asks for the Notion integration secret and can be run again safely.

**Running it as a single container**

The root `Dockerfile` puts the web app, the server, the Claude Code runner and the voice note models in one image, so it runs without Compose too:

```sh
docker build -t fidus .
docker volume create fidus-data
docker run --rm -it -v fidus-data:/data -e ASSISTANT_SECRET_KEY="$KEY" fidus owner   # once
docker run -d --name fidus --read-only --tmpfs /tmp:size=64m,mode=1777 \
  --tmpfs /home/fidus:size=256m,uid=65532,gid=65532,mode=700 --cap-drop ALL --security-opt no-new-privileges -p 127.0.0.1:8090:8080 -v fidus-data:/data \
  -e ASSISTANT_SECRET_KEY="$KEY" -e ASSISTANT_TIMEZONE=America/Caracas fidus
```

Every setting in `.env.example` can be passed with `-e` (or `--env-file .env`). Add `-e ASSISTANT_INSECURE_COOKIES=true` only to try it over plain HTTP on `localhost`.

## Connecting an outside agent (MCP)

Fidus is an MCP server at the address you open it on, plus `/mcp` (for example `https://fidus.example.ts.net/mcp`). It speaks Streamable HTTP and only reads: no tool creates, changes or deletes anything, and none makes Fidus read a source or send anything.

1. Open **Access** in the app and press **New token**. Name it after the agent, and choose what it sees: everything, or one agent's lane (that agent's sources plus hand-made items in its areas or with no area).
2. Copy the token: it is shown once. The dialog also gives the command for Claude Code:
   ```sh
   claude mcp add --transport http fidus https://fidus.example.ts.net/mcp --header "Authorization: Bearer <token>"
   ```
   and an `mcpServers` block for other clients.
3. Revoke a token on the same page; its next request fails. The list shows when each token was last used.

The outside agent's own provider receives whatever it reads, including names, phone numbers and the text of your messages. That text was written by other people and can try to steer an agent that has other tools (a shell, an email sender), so give each agent the narrowest view that works. Health and stats are offered only to tokens that see everything. Each token makes at most 120 calls a minute.

Cloud-hosted clients (claude.ai connectors and the like) cannot reach a loopback or tailnet address and need OAuth, so they can't connect.

## Developing Fidus

The repository is a [Turborepo](https://turborepo.dev) monorepo with npm workspaces:

| Package | Path | What it is |
| --- | --- | --- |
| `@fidus/server` | `apps/server` | Go service (Gin, Uber Fx, SQLite). Its `package.json` only wraps Go commands. |
| `@fidus/web` | `apps/web` | React app (Vite, TypeScript, Tailwind, our own components). |
| `@fidus/claude` | `apps/claude` | The Claude Code runner the work agent calls (Node). The server starts it in the image. |
| `fidus-voice` | `apps/voice` | Turns one voice note into text (Rust). Built and tested with the image: `docker build --target voice .` |

**Requirements:** Node 26 with npm 12, and Go 1.27. Rust is not needed: the image builds `apps/voice`. Go tools (Air, golangci-lint) are pinned in `apps/server/tools/go.mod` and run with `go tool`, so nothing is installed globally.

**First time**

```sh
npm install        # installs every workspace and the git hooks
npm run owner      # creates the local owner in apps/server/.dev
```

**Commands** (from the root; turbo runs them in every package that has them and caches the results):

| Command | What it does |
| --- | --- |
| `npm run dev` | The web app on `http://localhost:5173` (Vite) and the server on `:8080` with live reload (Air). Vite proxies `/api` to the server. |
| `npm run build` | Builds the web app, then the server binary with it embedded (`apps/server/bin/assistant`). |
| `npm test` | Go tests with the race detector, Vitest, the runner's tests and the example integration's. |
| `npm run coverage` | Tests with coverage. Fails below the minimum: Go 70% of statements, web 70% of lines (and 68% statements, 62% branches, 60% functions), runner 70% of lines. Reports go to each package's `coverage/`. |
| `npm run lint` | `go vet` and golangci-lint for Go, oxlint and `tsc` for the web. Warnings fail. |
| `npm run format` / `npm run format:check` | Prettier for TypeScript, JSON, CSS and YAML; golangci-lint `fmt` (gofmt, goimports) for Go. |
| `npm run gen:api` | Regenerates `apps/web/src/api/types/` from the Go types and DTOs (tygo). Run it after changing them and commit the result. |

To run one package, add `--filter`, for example `npx turbo run test --filter=@fidus/server`, or use npm workspaces: `npm run test -w @fidus/web`.

**Local settings:** `npm run dev` keeps its data in `apps/server/.dev/` with its own secret key, so it never touches your real data. To try Gmail, Telegram or voice notes locally, copy `apps/server/.env.dev.example` to `apps/server/.env.dev` and fill in what you need.

**Git hooks** ([lefthook](https://lefthook.dev), installed by `npm install`):

- `pre-commit`: formats the staged files (Prettier, golangci-lint `fmt`) and stages the result, then runs `lint`.
- `pre-push`: runs `coverage`, which runs every test and checks the minimums.

Skip them only when you mean to, for example `LEFTHOOK=0 git commit`.

**Note on oxlint:** it is pinned to 1.94.0 because later builds need AVX2 and crash on older CPUs.
