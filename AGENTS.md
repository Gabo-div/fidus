# Working on this repository

Read [README.md](README.md) first: it explains the services, the workflow and the guards. This file covers how to change things safely.

## Ground rules

- **The sources stay read-only.** Never add anything that sends, deletes, edits or marks as read in WhatsApp, Telegram or Gmail. This includes:
  - MCP tools;
  - endpoints;
  - OAuth scopes beyond `gmail.readonly`.
- **Keep the guards.** Message, email, image and transcript text is untrusted. Anything the model returns is checked in *Apply Guards*.
  - New behavior must not let another person close, postpone, rename or reassign a task.
  - It must not let anyone write a memory fact without the owner's confirmation.
- **Never commit:**
  - `.env`, `workflow/instance.json`, `data/`, `whatsapp-data/`, `telegram-data/`;
  - any token, email address, phone number or chat ID.
  - Secrets are entered by the owner in n8n or `.env`, never pasted into a chat.
- **Language:** code, comments, commits and docs in English. The Go app's web UI is in English; the n8n workflow's Notion pages and Telegram messages stay in Spanish.
- **Tests first:** write or extend a test, see it fail, then implement. Never change a test to make it pass.
- **Keep the lanes apart.** Work sources go only to the `claude` service, never to OpenRouter or the personal context. `workflow/tests/lanes.test.mjs` walks the graph from each trigger and must keep passing. A new step that both lanes share either works for both or gets a *Work Lane?* switch (condition `$('Define Window').first().json.lane`, or `$('Plan Compaction').first().json.lane` in the morning compaction, equals `work`; true branch = work).

## Changing the workflow

The live workflow is in n8n; `workflow/assistant.json` is its committed copy. With the n8n MCP server (configured in `.mcp.json`, token in `N8N_MCP_TOKEN`):

1. Before creating or modifying anything, call `get_user_preferences`.
2. Edit with `update_workflow` operations, then call `publish_workflow`. Unpublished changes don't run.
3. Run `workflow/export.sh`, then the tests, then commit `workflow/assistant.json`.
   - The node tests read the code from that file, so export before testing.

**Gotchas**
- **Node settings:** `addNode` silently drops node settings (`onError`, `executeOnce`, `alwaysOutputData`). Set them with a separate `setNodeSettings` operation, then read the node back to confirm.
- **Multiple items:** a node fed by several items runs once per item. Use `executeOnce` where one run is meant.
- **Credential IDs:** credentials are per node. A new Gmail account needs:
  - its own List/Jobs/Any?/Fetch nodes, with `ALIAS` set in its Jobs node;
  - an entry in `ALIASES` in *Plan Gmail*;
  - a `gmail:<alias>` row in `whatsapp_checkpoint`.
- **Images from the MCP Client:** the MCP Client node returns images as binary data (`binary.data_0`), not JSON. Read it with `this.helpers.getBinaryDataBuffer` in the next Code node.
- **OpenRouter calls:** need `reasoning: { enabled: false }`. Otherwise reasoning uses up `max_tokens` and the content comes back empty.
- **Chat model nodes** (*Model*, *Briefing Model*, *Compaction Model*) cannot turn reasoning off, so keep `maxTokens` high (32768). With 8192, a large run spent the whole budget on reasoning, returned nothing and failed.
- **The bot relay only receives.** `telegram/bot_relay.py` forwards bot updates to n8n; replies are sent by n8n's Telegram nodes. Keep the owner and secret checks in *Bot Update* and *Parse Bot Update*.
- **Notion:** the API is pinned to version `2025-09-03`, which uses **data source** IDs, not database IDs.
- **Notion select filters:** filtering on a select option that does not exist yet fails the whole query. Create the option first (update the data source's options, keeping every existing one), then publish the filter.
- **The claude service** gets untrusted text, so it runs Claude Code with `--tools ""`, `--strict-mcp-config` and no saved sessions. Keep it that way; its tests are in `apps/claude/tests/`. Fidus sends the agent's token as `Authorization: Bearer`, and the runner gives it to that run only; never log it. A request with no token (the n8n workflow) uses the service's own `CLAUDE_CODE_OAUTH_TOKEN`, and gets 401 when that is empty; the runner logs at startup when the fallback is on. Fidus never calls it for an agent without a token. The runner also caps the body (16 MiB, 413) and the queue (20 runs, 429), and shares `/health` checks per token for 30 s.
- **Importing** with `workflow/import.sh` deactivates the workflow. Publish it right after, or the hourly runs stop.

## The Go service (`apps/server/`, `apps/web/`)

The repo is a Turborepo monorepo (npm workspaces `apps/*`). Run everything from the root: `npm run dev`, `npm test`, `npm run coverage`, `npm run lint`, `npm run format`. The git hooks run format and lint before each commit and coverage before each push; don't skip them to get a change in. Go tools are pinned in `apps/server/tools/go.mod` (`go tool -modfile=tools/go.mod air|golangci-lint`); never add them to the app's `go.mod`.


- **Dependency injection with Uber Fx:** all wiring lives in `internal/app` (`Core()` for storage and services, `Serve()` adds HTTP). Packages expose plain constructors that take their dependencies, including a `now func() time.Time` clock, and don't import Fx. `internal/app/app_test.go` boots the real graph; keep it passing when adding providers.
- **HTTP with Gin:** routes are in `internal/api/api.go`. Request and response types live in `internal/api/dto.go` and are validated with `binding` tags: validation errors return 422, malformed or unknown fields return 400. Errors are `{"error": "..."}`.
- **Frontend types:** `npm run gen:api` runs tygo over the `model.go` of `tasks`, `memory`, `providers`, `sources` and `activity`, plus `api/dto.go`, and writes `apps/web/src/api/types/`. Commit the generated files.
- **Schema changes:** add a new numbered file under `apps/server/internal/db/migrations/`. Never edit one that has shipped. Each migration runs in a transaction with foreign keys off, so it can rebuild a table to change a `CHECK`; it fails if it leaves broken references.
- **Activity:** every change a source proposes or the owner makes is recorded with `activity.Record` inside the same transaction as the change, so the history never disagrees with the data. Resumen's stats read it.
- **Frontend:** no UI library. Our components live in `apps/web/src/components/ui` (Dialog with focus trap, Select as a WAI-ARIA combobox, OtpInput, Switch, Popover, Toast) and follow the design tokens in `apps/web/src/index.css`. Pages are lazy-loaded; mutations that the user sees right away are optimistic and roll back on error (`apps/web/src/api/queries.ts`). Fonts are bundled, not loaded from Google, because the CSP only allows `'self'`.
- **Areas and lanes in the Go service:** areas belong to agents (`agent_areas`), not sources. An agent picks one of its own areas for each suggestion (`ingest.pickArea`), and it only sees existing tasks and facts from sources routed to it (also after the source is deleted: `agent_id` keeps that agent) plus hand-made ones in one of its areas or with no area (`ingest.lane`); a hand-made item in an area no agent owns reaches no agent, and Health lists that area. The web mirrors the rule in `lib/lanes.ts` for the "Seen by" label. Keep `internal/ingest/lanes_test.go` passing.
- **Sources and agents:** connectors only read. Gmail is polled; WhatsApp (`internal/whatsapp`, a linked device via whatsmeow, sessions in `data/whatsapp.db`) and Telegram (`internal/telegram`, a user session via gotd, update state in `data/telegram/`) keep live sessions that write each message to `internal/inbox`. Never add calls that send, mark as read or set presence. `internal/syncer` polls Gmail and drains the inbox and hands messages to `internal/ingest`, which filters chats, drops what it already saw, asks the source's agent (`internal/agents`) and keeps only suggestions that pass its guards: they become `review` tasks and `proposed` facts with the original messages as context. Message text is fenced as untrusted data in the prompt, and so is a quoted reply (`reply_to`). Connector credentials are sealed per source (`syncer.Seal`).
- **Updates and Probably done:** an agent may add news to an open task it was shown (`ingest.guardUpdate`): a note plus the messages as context. `done: true` only moves the task to `likely_done`, remembering `previous_status`; the owner moves it to `done` or back (`tasks.Reopen`). Never let an agent change a task's title, date, area or status otherwise, or confirm a fact.
- **Media:** connectors download pictures, voice notes and PDFs within `media.Max*`, only for chats the source reads (`sources.Reads`). `ingest` turns them into one bracketed line of text before the agent sees the batch; the bytes are never stored with a task. Pictures go to the source's own agent (`agents.Describer`), so they stay in its lane. Voice notes go to `media.Transcriber`, today the local `whisper` service (`ASSISTANT_WHISPER_URL`); an external speech-to-text API would be another `Transcriber`, and it would see work audio, so route it per agent if you add one.
- **Modes:** `internal/modes` holds situations the owner switches on and off. Active ones are passed to agents as trusted context (`agents.Request.Modes`), to all agents or to the one the mode names.
- **Memory compaction:** `internal/compaction` runs hourly and, at most once a day per agent, asks that agent to merge repeated facts when its own confirmed facts pass `MaxChars`. A merge is a `proposed` fact with `Replaces`; `memory.Confirm` deletes the originals in the same transaction. Keep the anchor check (numbers and quoted names must survive).
- **Outputs:** `internal/outputs` sends the summary through the owner's own Telegram bot, only to the private chat that pressed Start with the output's one-time code. It is the only thing in Fidus that sends. The text is a template (no AI), and every title in it is HTML-escaped because it comes from messages Fidus read. Bot tokens are sealed per output and never logged; the Bot API puts the token in the URL, so transport errors are replaced, not wrapped.
- **Schedules:** each source has its own `sync_minutes` (null = `ASSISTANT_SYNC_MINUTES`); each output has times of day and weekdays in `ASSISTANT_TIMEZONE`, and a slot missed by more than two hours is skipped.
- **Security:** keep `http.CrossOriginProtection`, the security headers, the body limit and the session middleware on every private route. Anything a source or a model writes stays `proposed` or `review` until the owner acts.

## Testing against real data without side effects

A manual run of *Every Hour* is a real run: it writes to Notion and moves every checkpoint (the WhatsApp and `gmail:<alias>` rows in `whatsapp_checkpoint`, and each Telegram chat's position).

**To test safely:**
1. Temporarily remove the connections that write, for example:
   - *Apply Guards → Found Items?*
   - *Any Proposals? → Create Memory Page*
   - the trigger into the briefing.
2. If needed, widen the window inside the test only.
3. Run the workflow and inspect the execution with `get_workflow_execution`.
4. Restore every change.
5. Read the workflow back and confirm it is restored before publishing, in particular that *Define Window* `since` is `={{ $json.processed_until }}`.

## Tests

```sh
npm run lint && npm run coverage    # Fidus: server, web and the Claude runner
node --test workflow/tests/
python3 -m unittest discover -s workflow/tests
docker run --rm -v "$PWD/telegram":/app -w /app ghcr.io/astral-sh/uv:python3.11-bookworm-slim \
  sh -c "uv run -q pytest -q -p no:cacheprovider; rm -rf .venv"
```

The WhatsApp service is upstream [whatsapp-mcp](https://github.com/verygoodplugins/whatsapp-mcp) at `26c6957` plus `whatsapp/fork.patch`. To change it:
1. Edit the clone in `whatsapp-mcp/` and run its tests.
2. Regenerate the patch with `git -C whatsapp-mcp add -N . && git -C whatsapp-mcp diff > whatsapp/fork.patch`.
