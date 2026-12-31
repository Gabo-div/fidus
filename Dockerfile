# Fidus in one image: the Go binary with the web app embedded, the Claude Code runner and the voice note transcriber.
FROM node:26-bookworm-slim AS web
WORKDIR /src
COPY package.json package-lock.json ./
COPY apps/web/package.json apps/web/
COPY apps/server/package.json apps/server/
COPY apps/claude/package.json apps/claude/
# Install scripts only set up git hooks, which an image doesn't need.
RUN npm ci --ignore-scripts --no-audit --no-fund
COPY apps/web/ apps/web/
RUN npm run build -w @fidus/web

FROM golang:1.27-bookworm AS server
WORKDIR /src/apps/server
COPY apps/server/go.mod apps/server/go.sum ./
RUN go mod download
COPY apps/server/ ./
RUN rm -rf internal/web/dist/app
COPY --from=web /src/apps/web/dist ./internal/web/dist/app
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/assistant ./cmd/assistant \
    && mkdir -p /out/data

# Voice notes: a small program over tinyasr. It picks the right instructions for the CPU when it runs.
FROM rust:1.101.0-slim-bookworm AS voice
WORKDIR /src
COPY apps/voice/ ./
RUN cargo test --release --locked && cargo build --release --locked && install -D target/release/fidus-voice /out/fidus-voice

FROM debian:bookworm-slim AS models
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl && rm -rf /var/lib/apt/lists/*
WORKDIR /models
ARG MODELS=https://huggingface.co/TelegramMessenger/TinyASR/resolve/0b8ad96c026b90e3d47e20fa2b3d7b0c87a68239/models
RUN printf '%s\n' \
      '7f2dcfcf16abd076769291aff538afa48ae08697c1ec69b90c7b9896f28b2e20  en-es-it-pt.tzf.gz' \
      '4f4fd094f7d05a852d037c5c190c91fd2c0b87047f4f788da63ad7322e7fbc13  silero_vad.onnx.gz' \
      '40237963d6012b31ac8a62a3efe887f0a1a1a07ed6dd99bf0b3e48b739029876  tinylid.bin.gz' > sums \
    && for f in en-es-it-pt.tzf silero_vad.onnx tinylid.bin; do curl -fsSL -o "$f.gz" "$MODELS/$f.gz" || exit 1; done \
    && sha256sum -c sums && gunzip *.gz && rm sums

FROM node:22-bookworm-slim AS claude
ARG CLAUDE_CODE_VERSION=2.1.325
RUN npm install -g @anthropic-ai/claude-code@${CLAUDE_CODE_VERSION}

FROM node:22-bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tini && rm -rf /var/lib/apt/lists/* \
    && rm -rf /usr/local/lib/node_modules /usr/local/bin/npm /usr/local/bin/npx /usr/local/bin/corepack /opt/yarn* \
    && useradd --uid 65532 --home-dir /home/fidus --create-home --shell /usr/sbin/nologin fidus && chmod 700 /home/fidus
COPY --from=claude /usr/local/lib/node_modules/@anthropic-ai /usr/local/lib/node_modules/@anthropic-ai
RUN ln -s ../lib/node_modules/@anthropic-ai/claude-code/bin/claude.exe /usr/local/bin/claude
COPY apps/claude/runner.mjs apps/claude/server.mjs /claude/
COPY --from=voice /out/fidus-voice /voice/fidus-voice
COPY --from=models /models /voice/models
COPY --from=server /out/assistant /assistant
COPY --from=server --chown=65532:65532 /out/data /data
USER 65532:65532
WORKDIR /
ENV HOME=/home/fidus \
    ASSISTANT_DATA_DIR=/data \
    ASSISTANT_VOICE_DIR=/voice \
    ASSISTANT_CLAUDE_RUNNER=/claude/server.mjs
EXPOSE 8080
VOLUME ["/data"]
# tini reaps what Claude Code leaves behind.
ENTRYPOINT ["tini", "--", "/assistant"]
CMD ["serve"]
