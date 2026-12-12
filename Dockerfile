# Fidus in one image: the web app is built with the monorepo's lockfile and embedded in the Go binary.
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

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=server /out/assistant /assistant
COPY --from=server --chown=nonroot:nonroot /out/data /data
USER nonroot
ENV ASSISTANT_DATA_DIR=/data
EXPOSE 8080
VOLUME ["/data"]
ENTRYPOINT ["/assistant"]
CMD ["serve"]
