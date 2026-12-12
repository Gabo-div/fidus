FROM node:22-bookworm-slim
ARG CLAUDE_CODE_VERSION=2.1.325
RUN npm install -g @anthropic-ai/claude-code@${CLAUDE_CODE_VERSION} && npm cache clean --force
ENV DISABLE_AUTOUPDATER=1 \
    CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1
WORKDIR /app
COPY runner.mjs server.mjs ./
# Claude Code runs from an empty directory, as an unprivileged user with nothing to read.
RUN mkdir /work && chown node:node /work
USER node
WORKDIR /work
CMD ["node", "/app/server.mjs"]
