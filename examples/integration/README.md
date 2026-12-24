# Example integration

It answers `!hello` with a greeting, and `!count` with the number of characters of the message you quote. It is one file for Node 22 or newer, with no dependencies. The API it uses is in [the reference](../../docs/integrations.md).

## Set it up in Fidus

1. Start Fidus with `ASSISTANT_INTEGRATIONS=true`.
2. Open **Integrations**, press **New integration** and paste `manifest.json`.
3. Choose an account and its chats, then **Answers my commands**.
4. Create it with a code from your authenticator app. Copy the key.

## Keep the key in a file

In this folder, run these. After `cat`, paste the key, press Enter, then Ctrl-D.

```sh
mkdir -m 700 secrets
cat > secrets/fidus_key
chmod 644 secrets/fidus_key
```

The folder keeps other users out. The file itself is readable so that the container's user can read it. Git ignores the folder.

## Run it with Node

Use this address when Fidus runs on the same machine:

```sh
FIDUS_URL=http://127.0.0.1:8090 FIDUS_KEY_FILE=secrets/fidus_key node integration.mjs
```

Send `!hello` in a chat you chose. Press Ctrl-C to stop. Across a network, use HTTPS.

## Run it with Docker

The example needs one network shared with Fidus. In Fidus's folder, create `compose.override.yaml` with this, or add it to the one you have:

```yaml
services:
  assistant:
    networks: [default, example]

networks:
  example:
    name: fidus-example
```

Run `docker compose up -d` in Fidus's folder. Then run it here:

```sh
docker compose up -d
docker compose logs
```

The example reaches Fidus at `http://assistant:8080`. On that network it sees that one port, and no other part of Fidus.

Give each integration a network of its own, as this one has, or share one only among programs you trust: on a shared network they can reach each other, and their keys cross it in plain HTTP.

## When something changes

- **A pause.** The example goes on asking and gets nothing until you resume. What was written meanwhile is never answered.
- **A revoked key.** The example stops. Docker starts it again, and it stops again. Run `docker compose stop` to end that. With a new key in the file, run `docker compose restart`.
- **A restart.** It forgets which events it answered. Fidus may send some again. Each answer's `Idempotency-Key` is the event's id, so nobody gets it twice.

## Test it

```sh
node --test
```

The test uses a small pretend Fidus on this machine. It needs no account.
