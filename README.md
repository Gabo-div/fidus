# n8n Assistant

A self-hosted personal assistant that reads your WhatsApp, Telegram and Gmail, keeps a task list and a memory in Notion, and reports to you through a Telegram bot. It only reads: it never sends, deletes or marks anything as read in your accounts.

- **Every hour:**
  - reads new messages from the chats you allow;
  - describes pictures and transcribes voice notes;
  - extracts tasks, waiting-ons and events into Notion;
  - proposes memory facts;
  - sends you a summary of what changed.
- **Every morning at 7:00:**
  - sends a briefing: overdue, today, the next 7 days, waiting-ons and tasks to review;
  - includes a digest of the Telegram channels you follow;
  - compacts the memory if it has grown past a size limit.
- **Every hour at :30:** reminds you of timed tasks due in about two hours. Only Notion and Telegram are involved, no model.
- **On any failure:** sends you an alert on Telegram.
- **When you message the bot:** answers `/status`, runs a read on `/run`, adds chats with `/allow`, and lets you confirm or reject memory proposals with buttons.
- **Optional work lane:** work Gmail accounts are read separately every hour at :20, by Claude Code with your own Claude subscription instead of OpenRouter (see [Work lane](#work-lane)).

Everything runs in Docker on your own machine. The only data that leaves it goes to the model providers (OpenRouter with zero-data-retention routing for personal sources, Claude for the work lane) and to Notion.

## Go rewrite (in progress, branch `go-rewrite`)

The n8n workflow is being replaced by a single Go service with its own web app. While it is built, n8n keeps running.

- **One container, one port:** the Go binary serves the API under `/api/` and the built React app for everything else.
- **Built in, no Notion:** a kanban board (To review, To do, In progress, Waiting, Probably done, Done) and the memory, both stored in SQLite.
- **Sign-in:** one owner account, password (Argon2id) plus an authenticator code (TOTP). Codes can't be reused, logins are rate limited, and sessions live in an `HttpOnly`, `SameSite=Strict` cookie.
- **Hardening:**
  - cross-origin writes are rejected;
  - a strict Content-Security-Policy;
  - secrets at rest are encrypted with `ASSISTANT_SECRET_KEY`;
  - the container is distroless, read-only, non-root and has no capabilities.
- **Sources and agents:** Gmail (inbox without Promotions and Social, plus Sent), WhatsApp (linked device, QR) and Telegram (your account, channels included) are set up in the app, each with its own agent, read interval, chat filter and instructions. Areas belong to agents: each agent files suggestions under its own areas and only sees the hand-made tasks and facts in them or with no area.
- **What the agents read:** replies come with the message they answer. Pictures are described by the source's own agent, voice notes are transcribed by the local `whisper` service, and PDFs (from chats and Gmail attachments) are read as text. All of it is as untrusted as the messages.
- **Updates and Probably done:** news about an open task is added to it as a note with the messages behind it. When the messages show a task was finished (you said so, or a real notification such as a merged pull request), it moves to *Probably done*; only you move it to Done, or back with *Not yet*. Agents never change a task's title, date or status otherwise.
- **Modes:** situations you switch on and off (a support rotation, exam week, a trip). While one is on, its text goes to every agent, or only to the agent you chose. Switch them in the app or with `/modes` in your bot.
- **Memory compaction:** once a day, when an agent's confirmed facts pass 6,000 characters, it proposes merging facts that repeat each other. A merge must keep every number and quoted name; confirming it replaces the originals.
- **Outputs:** your own Telegram bot gets the scheduled summary, alerts when a source breaks, reminders two hours before a deadline and each new proposal with Accept/Discard buttons. It answers `/status`, `/run`, `/allow`, `/modes` and `/help`, and asks Done/Not yet for tasks that are probably done.

**Moving over from n8n**

1. Set `TELEGRAM_APP_ID` and `TELEGRAM_APP_HASH` (the same values as `TELEGRAM_API_ID`/`TELEGRAM_API_HASH`), and for Gmail `ASSISTANT_PUBLIC_URL`, `GOOGLE_CLIENT_ID` and `GOOGLE_CLIENT_SECRET` with the redirect URI `<ASSISTANT_PUBLIC_URL>/api/oauth/google/callback`.
2. Bring your tasks and memory over: `docker compose run --rm -it assistant import-notion <tasks data source ID> <memory data source ID>`. It asks for the Notion integration secret, imports open tasks and confirmed or proposed facts, and can be run again safely.
3. Add your agents (OpenRouter, and the `claude` service for work, with a token from `claude setup-token` pasted in its form), then your sources. Give each agent its areas (work ones to Claude, personal ones to OpenRouter) and route work sources to Claude: an agent only sees tasks and facts from its own sources, plus the hand-made ones in its areas or with no area.
4. Link WhatsApp and Telegram from the app. Fidus is one more linked device, so the n8n services can keep running until you switch.
5. Create a **new** bot with @BotFather for the output (the old one is used by the n8n relay), add it under Outputs and press Start.
6. For voice notes, start the `whisper` service: `docker compose up -d --build whisper`. It uses `ggml-small.bin` from `WHISPER_MODELS_DIR` (by default the model the n8n WhatsApp service already downloaded).
7. Recreate the support rotation as a mode (for example *Support rotation*, only for the Claude agent).
8. When Fidus is working, unpublish the n8n workflow and stop `n8n`, `whatsapp` and `telegram`. Keep the model file if `WHISPER_MODELS_DIR` points into `whatsapp-data`.

**Left behind on purpose:** the morning Telegram channel digest (channels are now ordinary chats of a Telegram source) and the AI-written morning briefing (the summary is a template). Tasks are never closed automatically: a verified notification moves them to *Probably done*.

**Running it with Docker Compose**

1. Set `ASSISTANT_SECRET_KEY` in `.env` (`openssl rand -base64 32`). Keep a copy somewhere safe: without it, stored secrets can't be read.
2. Run `docker compose up -d --build assistant` (add `whisper` for voice notes and `claude` for the work agent).
3. Run `docker compose run --rm -it assistant owner` to create the owner. It asks for a username and a password (at least 12 characters, checked before you repeat it), draws a QR code for your authenticator app and saves the account only once you type a valid code from the app. If an owner already exists it warns you and changes nothing unless you type `yes`; replacing it signs out every session.
4. Open `http://127.0.0.1:8090` or publish it on the tailnet with `tailscale serve`. Session cookies are `Secure`, so outside `localhost` use HTTPS.

**Running it as a single container**

The root `Dockerfile` builds the web app and embeds it in the Go binary, so one image is the whole app:

```sh
docker build -t fidus .
docker volume create fidus-data
docker run --rm -it -v fidus-data:/data -e ASSISTANT_SECRET_KEY="$KEY" fidus owner   # once
docker run -d --name fidus -p 127.0.0.1:8090:8080 -v fidus-data:/data \
  -e ASSISTANT_SECRET_KEY="$KEY" -e ASSISTANT_TIMEZONE=America/Caracas fidus
```

Every setting in `.env.example` can be passed with `-e` (or `--env-file .env`). Without `ASSISTANT_WHISPER_URL` voice notes are skipped; add `-e ASSISTANT_INSECURE_COOKIES=true` only to try it over plain HTTP on `localhost`.

## Developing Fidus

The repository is a [Turborepo](https://turborepo.dev) monorepo with npm workspaces:

| Package | Path | What it is |
| --- | --- | --- |
| `@fidus/server` | `apps/server` | Go service (Gin, Uber Fx, SQLite). Its `package.json` only wraps Go commands. |
| `@fidus/web` | `apps/web` | React app (Vite, TypeScript, Tailwind, our own components). |
| `@fidus/claude` | `apps/claude` | The Claude Code runner the work agent calls (Node). |

The n8n setup (`workflow/`, `whatsapp/`, `telegram/`) stays outside the workspaces until n8n is switched off.

**Requirements:** Node 26 with npm 12, Go 1.27 and `ffmpeg` only if you run `whisper` outside Docker. Go tools (Air, golangci-lint) are pinned in `apps/server/tools/go.mod` and run with `go tool`, so nothing is installed globally.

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
| `npm test` | Go tests with the race detector, Vitest and the runner's tests. |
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

## How it works

```
WhatsApp ── whatsapp (bridge + read-only MCP server) ─┐
Telegram ── telegram (MTProto reader + whisper) ──────┼──► n8n workflow "Assistant" ──► Notion (Tasks, Memory)
Gmail ───── Gmail API (read-only OAuth) ──────────────┘          │                 └──► Telegram bot (you)
                                                                  ├── OpenRouter (DeepSeek: text and vision)
Work Gmail ── Gmail API (read-only OAuth) ──► work lane ──────────┴── claude (Claude Code, headless)
```

| Service | What it is |
|---|---|
| `n8n` | Runs the single workflow in [`workflow/assistant.json`](workflow/assistant.json). Reachable only on localhost; remote access goes through Tailscale Serve. |
| `whatsapp` | [verygoodplugins/whatsapp-mcp](https://github.com/verygoodplugins/whatsapp-mcp) with [`whatsapp/fork.patch`](whatsapp/fork.patch) applied. The patch removes every tool that sends or changes anything, keeps message text out of the logs, and hides the pairing secret. Voice notes are transcribed locally with whisper.cpp. |
| `telegram` | [`telegram/`](telegram), a small Telethon reader logged in as **you** (not a bot). It exposes `/dialogs`, `/messages` and `/media` to the compose network only. Voice notes are transcribed locally; pictures are resized for the vision model. It also relays your messages to the bot (see [Bot commands](#bot-commands)). |
| `claude` | [`apps/claude/`](apps/claude), optional. Runs Claude Code headless (`claude -p`) with your subscription for the work lane: no tools, no MCP servers, no saved sessions, one run at a time. It holds no token: Fidus sends the Claude agent's token with each job. Reachable only from the compose network. |

### The hourly run

1. **Window:** every source resumes where it stopped.
   - WhatsApp and each Gmail account have their own checkpoint; Telegram keeps the last message read in each chat.
   - A source that fails keeps its position, so nothing is skipped, and the other sources carry on.
   - Each source reads at most a fixed amount of text per run: about 60,000 characters for WhatsApp, 30,000 for Telegram, and 20,000 and 50 emails per Gmail account. After a long gap, for example if the machine was off, the backlog is read oldest first over the following runs instead of overflowing the model.
2. **Sources:**
   - **WhatsApp:** only chats in the `whatsapp_allowed_chats` data table, plus the older messages they reply to.
   - **Telegram:** chats with `tasks = true` in `telegram_chats`.
   - **Gmail:** Primary and Sent for every connected account.
3. **Media:**
   - Up to 20 pictures per run are described by the vision model.
   - Up to 10 Telegram voice notes are transcribed.
   - Up to 5 PDF or picture attachments per Gmail account and run. PDFs are read **locally** (n8n's PDF reader), so their text never goes to a third party; pictures go to the vision model. Logos, inline signature images and files over 5 MB are skipped.
   - Other media is tagged (`[video]`, `[attachment: …]`) but not read.
4. **Extraction:**
   - The model receives:
     - the transcript;
     - your open tasks;
     - the memory facts you confirmed.
   - It returns:
     - tasks (with a confidence and an irony score);
     - memory proposals.
5. **Guards:** deterministic checks after the model (see below).
6. **Notion:**
   - New tasks are created.
   - Existing tasks are updated, and each update is appended to the page as a note.
   - Memory proposals are saved as `Proposed`, and are only used once you set them to `Confirmed`.
7. **Summary:** what changed is sent to your Telegram bot chat.

### Guards against prompt injection and sarcasm

Messages are written by other people, so nothing they say is trusted just because the model repeated it. After the model answers, code checks every item:

- **Real sources only.** Every item must cite a message that exists in this run, with a quote that appears in it. Otherwise it's dropped.
- **The sender comes from the source, not the model.** Only messages that are verifiably yours count as "Me": WhatsApp's from-me flag, Telegram's outgoing flag, or Gmail's Sent label. Anyone who names themselves "Me" is relabelled.
- **Only you can change your tasks.** Changes requested by other people are held, and the task is set to **To review** with a note saying what wasn't applied. Held changes include:
  - closing a task;
  - postponing it;
  - renaming it;
  - turning your task into someone else's.
- **Verified notifications can close a task.** The one exception to the rule above: an email that Gmail verified (DMARC pass, read from Gmail's own *Authentication-Results* header) as sent by `bitbucket.org` saying a pull request was merged, or by `atlassian.net` saying an issue moved to Done, Resolved or Closed, closes the task whose title has the same PR number or issue key. The task gets a note saying so.
- **Sarcasm.** The model scores how likely a statement is not literal. With an irony score of 0.3 or more, even your own "ya terminé 🙄" goes to review instead of closing the task.
- **Email is the least trusted source.** New tasks that come only from inbound email go to review. The model is told to treat requests for codes or payments as possible phishing.
- **Floods.** More than 5 items from one sender in one run go to review.
- **Links.** A link the model writes that isn't in the source messages is removed.

### Memory compaction

At 7:00 the workflow measures your confirmed memory. Above 6,000 characters (`MAX_MEMORY_CHARS` in *Plan Compaction*), the model merges facts that repeat each other.

Code rejects a merge if:
- it loses a number, a date or a quoted chat name;
- it invents a fact ID, or reuses a fact already merged into another group.

Each merged fact is created first, with the original facts copied into its page. Only then are the originals moved to the Notion trash, which keeps them for 30 days. You get a Telegram message listing each merge.

## Work lane

The same workflow has a second, separate lane for work accounts, so their emails never reach OpenRouter or the personal context.

- **Trigger:** *Every Hour (work)* at :20 marks the run as the work lane. *Define Window* sets `lane` and `lane_area`, and the *Work Lane?* switches route each step.
- **Sources:** only the work Gmail accounts (`hyros`, `ensolvers`), Inbox and Sent; no WhatsApp or Telegram. Each account keeps its own `gmail:<alias>` checkpoint, and the lane its own `work` row, so it never moves the WhatsApp checkpoint.
- **Model:** extraction and pictures go to the `claude` service. PDFs are still read locally. The prompt and schema are the same as the personal lane's, built in *Extraction Prompt*.
- **Notion:** work tasks and memory facts always get Area `Hyros/Ensolvers`; the model cannot change it. Each lane's queries only return its own area, so the personal model never sees work tasks or facts.
- **Guards and Telegram:** the same guards apply. Run summaries start with 💼 *Trabajo*, and the morning briefing sends work tasks as their own message, built by code without any model.
- **Memory compaction:** *Every Morning (work)* at 7:10 compacts only the work facts, with Claude and the same checks as the personal compaction.
- **Status:** `/status` shows whether the `claude` service is up and logged in, and how far the work accounts have been read.

To set it up, run `claude setup-token`, put the token in `.env` as `CLAUDE_CODE_OAUTH_TOKEN`, create a Google credential per work account, add a `gmail:<alias>` checkpoint row per account and a `work` row, and fill the `CREDENTIAL_GMAIL_HYROS_*` and `CREDENTIAL_GMAIL_ENSOLVERS_*` values in `instance.json`. Check that your plan and your employer allow using your subscription this way.

## Repository layout

```
compose.yaml              the services
Dockerfile                Fidus in one image: the web app embedded in the Go binary
package.json, turbo.json  the monorepo: npm workspaces and turbo tasks
lefthook.yml              git hooks
apps/server/              Go service (Gin, Uber Fx): cmd/assistant, internal/app (wiring), internal/* packages and tests
apps/web/                 React app (Vite, TypeScript, Tailwind, our own components) and its tests
apps/claude/              Claude Code runner for the work lane (Node) and its tests
whisper/                  whisper.cpp server that transcribes voice notes for Fidus
.env.example              settings for compose
telegram/                 Telegram reader (Python, uv) and its tests
whatsapp/                 Dockerfile, entrypoint and patch for the WhatsApp service
workflow/assistant.json   the n8n workflow, with personal values replaced by __PLACEHOLDERS__
workflow/instance.example.json   the values the placeholders stand for (copy to instance.json)
workflow/import.sh        fills the placeholders from instance.json and imports into n8n
workflow/export.sh        exports the live workflow back to assistant.json, placeholders and all
workflow/tests/           tests for the workflow's code nodes, run against assistant.json
```

`workflow/instance.json`, `.env`, `data/` (n8n), `whatsapp-data/`, `telegram-data/` and the `whatsapp-mcp/` clone are never committed.

## Setting it up for yourself

You need:
- a Linux machine that stays on, with Docker (Compose v2) and git;
- optionally Tailscale, to reach n8n from your phone;
- accounts on Notion, OpenRouter, Telegram and Google;
- WhatsApp on your phone.

### 1. Code and models

```sh
git clone https://github.com/Gabo-div/n8n-assistant.git && cd n8n-assistant
git clone https://github.com/verygoodplugins/whatsapp-mcp.git
git -C whatsapp-mcp checkout 26c6957
git -C whatsapp-mcp apply ../whatsapp/fork.patch

mkdir -p whatsapp-data/models
curl -L -o whatsapp-data/models/ggml-small.bin \
  https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-small.bin
```

### 2. Settings and containers

1. Run `cp .env.example .env`, then fill in:
   - **Timezone:** `GENERIC_TIMEZONE`.
   - **Tailscale name:** `N8N_HOST`, from `tailscale status`.
   - **Telegram API:** `TELEGRAM_API_ID` and `TELEGRAM_API_HASH`, from <https://my.telegram.org> → *API development tools*.
2. Run `docker compose up -d --build`. The first build compiles whisper.cpp and takes a few minutes.
3. Run `tailscale serve --bg 5678` to reach `https://<N8N_HOST>` from your tailnet. Without Tailscale, use `http://localhost:5678` and set `N8N_HOST=localhost` plus `N8N_PROTOCOL=http` in compose.
4. Open n8n and create your owner account. Turn on two-factor authentication under *Settings → Personal*.

### 3. Link WhatsApp and Telegram

**WhatsApp**
1. Run `docker compose logs -f whatsapp`.
2. On your phone, scan the QR code under *WhatsApp → Linked devices*.

**Telegram**
1. Run `docker compose run --rm -it telegram python login.py`.
2. Scan the QR code under *Telegram → Settings → Devices*, or add `--code` to log in with your phone number instead.
3. Then run `docker compose restart telegram`.

### 4. Notion

1. Create an internal integration at <https://www.notion.so/my-integrations>. Copy its secret for the n8n credential.
2. Create two databases and share both with the integration (*⋯ → Connections*).

**Tasks**

| Property | Type | Options |
|---|---|---|
| Task | Title | |
| Status | Select | To do, In progress, Waiting, Done, To review |
| Type | Select | My action, Waiting on, Event |
| Area | Select | Work, University, Courses, Dolita, Personal (see [Customizing](#customizing)) |
| Due | Date | |
| Counterpart | Text | |
| Chat | Select | |
| Source | Select | WhatsApp, Telegram, Gmail |
| Source key | Text | |
| Source time | Date | |
| Confidence | Number | |

**Memory**

| Property | Type | Options |
|---|---|---|
| Fact | Title | |
| Status | Select | Proposed, Confirmed, Rejected |
| Area | Select | General plus the same areas as Tasks |
| Source | Text | |
| Source time | Date | |

The workflow uses Notion API version `2025-09-03`, which works with **data source** IDs. Get each database's ID from *⋯ → Manage data sources → Copy data source ID*.

### 5. Telegram bot, OpenRouter and Google

- **Telegram bot:**
  1. Create the bot with [@BotFather](https://t.me/BotFather) and keep its token.
  2. Send it any message, then open `https://api.telegram.org/bot<TOKEN>/getUpdates`. Your chat ID is `message.chat.id`.
  3. For bot commands, put the same token in `.env` as `TELEGRAM_BOT_TOKEN`, and a long random string (`openssl rand -hex 32`) as `BOT_RELAY_SECRET` in both `.env` and `workflow/instance.json`. Then run `docker compose up -d telegram`.
- **OpenRouter:** create an API key at <https://openrouter.ai/keys>. The workflow uses `deepseek/deepseek-v4.1-flash-1017` for text and images.
- **Gmail:**
  1. Create **one** Google Cloud project and enable the Gmail API.
  2. On the OAuth consent screen, choose *External* and add each Gmail address as a test user.
  3. Create an OAuth client of type *Web application*, with the redirect URI `https://<N8N_HOST>/rest/oauth2-credential/callback`.
  4. Once every account is connected (step 6), set the app to *In production*. In *Testing*, Google expires the tokens every 7 days. The "unverified app" warning is expected; choose *Advanced → Continue*.

### 6. n8n credentials and data tables

Create these credentials in n8n:

| Credential type | Notes |
|---|---|
| OpenRouter | Your API key. |
| Notion API | Your integration secret. |
| Telegram API | Your bot token. |
| Google OAuth2 API | One per Gmail account, all with the same client ID and secret. Scope: `https://www.googleapis.com/auth/gmail.readonly`. Use *Sign in with Google* and pick that account. |

Create these data tables under *Overview → Data tables*:

| Table | Columns |
|---|---|
| `whatsapp_checkpoint` | `source` (string), `processed_until` (string). Add a row with `source = whatsapp` and one per Gmail account with `source = gmail:<alias>` (`gmail:personal`, `gmail:valles`), each with `processed_until =` the ISO time to start from, such as `2026-01-01T00:00:00Z`. |
| `assistant_settings` | `key` (string), `value` (string). Add a row with `key = support`, `value = off`. |
| `whatsapp_task_keys` | `key` (string), `notion_page_id` (string) |
| `whatsapp_allowed_chats` | `jid` (string), `name` (string) |
| `telegram_chats` | `chat_id` (string), `title` (string), `tasks` (boolean), `tasks_last_id` (number), `digest_last_id` (number) |

The ID of each credential and data table is the last part of its URL in n8n.

### 7. Import the workflow

```sh
cp workflow/instance.example.json workflow/instance.json
# fill in every value
workflow/import.sh
```

Then, in n8n:
1. Open the workflow and check that every node shows its credential.
2. Under *Settings*, set the error workflow to the workflow itself.
3. Publish it.

**Gmail accounts:** the workflow has nodes for two accounts, `personal` and `valles`.
- **To rename an account:** rename its four nodes, set `ALIAS` in its *Gmail Jobs* node, update `ALIASES` in *Plan Gmail*, and rename its `gmail:<alias>` checkpoint row.
- **For fewer accounts:** delete that account's four nodes and remove it from `ALIASES`.
- **For more accounts:** duplicate the four nodes of an existing account, give them the new credential, set `ALIAS` in the copied *Gmail Jobs* node, add the alias to `ALIASES` and add its checkpoint row. Every *List Gmail* node after the first needs *Execute Once* turned on.

### 8. Choose what it reads

**WhatsApp:** add a row to `whatsapp_allowed_chats` for each chat. To list your chats and their JIDs:

```sh
docker exec whatsapp python -c "import sqlite3; [print(*r) for r in sqlite3.connect('/data/store/messages.db').execute('select jid, name from chats order by last_message_time desc limit 50')]"
```

**Telegram:** add a row to `telegram_chats` for each chat. Use `tasks = true` for chats to extract tasks from. Every row is included in the morning digest. To list your chats and their IDs:

```sh
docker exec telegram python -c "import urllib.request; print(urllib.request.urlopen('http://localhost:8080/dialogs').read().decode())"
```

You can also do this from Telegram with `/allow <part of the name>` once the bot is set up.

**Memory:** start your memory by adding facts to the Memory database with Status `Confirmed`, for example: *"The chat 'X' is my university group; everything there goes in University."*

## Bot commands

Only your own private chat with the bot is obeyed; anything else is ignored before it creates an execution.

| Command | What it does |
|---|---|
| `/status` | Whether WhatsApp, Telegram and the `claude` service are connected, how far each source has been read, and how many tasks are waiting for review. |
| `/run` | Reads new messages now instead of waiting for the hour. Refused from :55 to :05, when the scheduled run would read the same window. |
| `/allow <name>` | Searches your WhatsApp and Telegram chats and sends one message per match with a button to add it. A Telegram chat is added with `tasks = true`. |
| `/soporte on\|off` | Whether you are on the Hyros support rotation (stored in the `assistant_settings` data table). The work extraction then puts HPC tickets and the technical-support channel first; work summaries and the work briefing show 🛟 Soporte: ON/OFF. `/soporte` alone shows it. |
| `/help` | Lists the commands. |

Memory proposals arrive as messages with ✅ Confirmar / ❌ Rechazar buttons, which set their Status in Notion.

**How it reaches n8n:** n8n is not reachable from the internet, so Telegram cannot call its webhook. [`telegram/bot_relay.py`](telegram/bot_relay.py), inside the `telegram` service, long-polls the Bot API and forwards each update to n8n's *Bot Update* webhook over the compose network, with `BOT_RELAY_SECRET` in a header. The webhook only runs for requests that carry the secret and come from your chat ID. Replies are sent by n8n.

## Customizing

- **Areas:**
  - They're defined in the *Tasks Schema* enum and the `AREA` maps in *Map to Notion*, *Map Memory Proposals* and *Apply Compaction*.
  - The *Extract Tasks* prompt describes each area.
  - Change all of these together, along with the Notion select options.
- **Your writing style:** the irony paragraph in the *Extract Tasks* system prompt describes how the owner writes sarcastically. Rewrite it for yourself.
- **Limits:**
  - `MAX_IMAGES` and `MAX_VOICE_NOTES` in *Build Transcript* and *Merge Sources*.
  - Text per run: `MAX_WHATSAPP_CHARS` in *Filter Messages*, `MAX_TELEGRAM_CHARS` in *Merge Sources*, and `MAX_GMAIL_CHARS` in *Gmail Result*. Emails per run: `MAX_EMAILS_PER_RUN` in *Plan Gmail*.
  - `MAX_ITEMS_PER_SENDER` and `DOUBTFUL_IRONY` in *Apply Guards*.
  - `MAX_MEMORY_CHARS` in *Plan Compaction*.
- **Schedule:** the *Every Hour* and *Every Morning* trigger nodes.

## Working on it

- **Coding agents:** [AGENTS.md](AGENTS.md) is the guide for coding agents working on this repo; `CLAUDE.md` imports it. To let them use n8n:
  1. In n8n, open *Settings → Instance-level MCP*, turn it on and copy the access token.
  2. Export it in your shell: `export N8N_MCP_TOKEN=…`.
  3. [`.mcp.json`](.mcp.json) then connects to `http://127.0.0.1:5678/mcp-server/http`.
- **After editing the workflow in n8n:** run `workflow/export.sh` and commit `workflow/assistant.json`.
  - The export refuses to write if it finds an email address, a tailnet host or a phone number that isn't covered by `instance.json`.
- **Tests:**
  - Workflow: `node --test workflow/tests/` and `python3 -m unittest discover -s workflow/tests`.
  - Fidus (server, web and Claude runner): `npm test`, see *Developing Fidus*.
  - Telegram reader: `cd telegram && uv run pytest`.
- **Backups:** `data/` is n8n itself, including the workflow history, executions and credentials.
  - `data/config` holds the key that decrypts your credentials. Back it up somewhere safe; without it the credentials are unrecoverable.
  - Execution history contains message text and images; n8n deletes executions older than 14 days by default.
- **Forgot the n8n password:** run `docker exec n8n n8n user-management:reset && docker compose restart n8n`.
  - This clears only the owner's login. Workflows, credentials and data are kept.

## Limits

- Only the chats you list are read, but within them every message reaches the model provider.
- Sarcasm detection depends on the model.
- Other people can still create tasks for review and add notes to your tasks.
- Videos, and attachments other than PDFs and pictures, are not read. Scanned PDFs have no text and stay unread.
- Catching up after a long gap takes several hourly runs, and tasks from that period appear gradually. An account with more than 500 new emails in one window reads only the newest 500 of them, and says so in an alert.
