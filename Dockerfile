# syntax=docker/dockerfile:1

# -----------------------------------------------------------------------------
# Stage 1: Build Go binaries (baton-server, baton-migrate, baton CLI + 6-OS dist)
# -----------------------------------------------------------------------------
FROM golang:bookworm AS go-builder

ENV CGO_ENABLED=0 \
    GOTOOLCHAIN=auto

WORKDIR /src/server

# Cache Go toolchain (as declared in server/go.mod) and module downloads first.
COPY server/go.mod server/go.sum ./
RUN go mod download

COPY server/ ./

ARG VERSION=0.2.0
ARG COMMIT=docker
ARG TARGETOS=linux
ARG TARGETARCH
ARG BUILD_CLI_DIST=1

RUN set -eux; \
    ARCH="${TARGETARCH:-$(go env GOARCH)}"; \
    LDFLAGS="-s -w -X baton/server/internal/buildinfo.Version=${VERSION} -X baton/server/internal/buildinfo.Commit=${COMMIT}"; \
    mkdir -p /out /out/cli-dist; \
    GOOS="${TARGETOS}" GOARCH="${ARCH}" go build -trimpath -ldflags "${LDFLAGS}" -o /out/baton-server ./cmd/server; \
    GOOS="${TARGETOS}" GOARCH="${ARCH}" go build -trimpath -ldflags "${LDFLAGS}" -o /out/baton-migrate ./cmd/migrate; \
    GOOS="${TARGETOS}" GOARCH="${ARCH}" go build -trimpath -ldflags "${LDFLAGS}" -o /out/baton ./cmd/baton; \
    if [ "${BUILD_CLI_DIST}" = "1" ]; then \
      GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags "${LDFLAGS}" -o /out/cli-dist/baton-darwin-arm64 ./cmd/baton; \
      GOOS=darwin  GOARCH=amd64 go build -trimpath -ldflags "${LDFLAGS}" -o /out/cli-dist/baton-darwin-amd64 ./cmd/baton; \
      GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags "${LDFLAGS}" -o /out/cli-dist/baton-linux-amd64 ./cmd/baton; \
      GOOS=linux   GOARCH=arm64 go build -trimpath -ldflags "${LDFLAGS}" -o /out/cli-dist/baton-linux-arm64 ./cmd/baton; \
      GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "${LDFLAGS}" -o /out/cli-dist/baton-windows-amd64.exe ./cmd/baton; \
      GOOS=windows GOARCH=arm64 go build -trimpath -ldflags "${LDFLAGS}" -o /out/cli-dist/baton-windows-arm64.exe ./cmd/baton; \
    else \
      cp /out/baton "/out/cli-dist/baton-${TARGETOS}-${ARCH}"; \
    fi

# -----------------------------------------------------------------------------
# Stage 2: Production Go API Server & Migration target
# -----------------------------------------------------------------------------
FROM debian:bookworm-slim AS server

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl git \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --system --gid 10001 baton \
    && useradd --system --uid 10001 --gid baton --create-home --home-dir /home/baton --shell /usr/sbin/nologin baton \
    && mkdir -p /app/data/storage /app/cli-dist \
    && chown -R baton:baton /app

COPY --from=go-builder --chown=baton:baton /out/baton-server /usr/local/bin/baton-server
COPY --from=go-builder --chown=baton:baton /out/baton-migrate /usr/local/bin/baton-migrate
COPY --from=go-builder --chown=baton:baton /out/baton /usr/local/bin/baton
COPY --from=go-builder --chown=baton:baton /out/cli-dist/ /app/cli-dist/

WORKDIR /app

ENV BATON_ENV=production \
    BATON_HOST=0.0.0.0 \
    BATON_PORT=8080 \
    BATON_STORAGE_DIR=/app/data/storage \
    BATON_CLI_DIST_DIR=/app/cli-dist

USER baton

EXPOSE 8080

HEALTHCHECK --interval=10s --timeout=3s --start-period=10s --retries=5 \
  CMD curl -fsS http://127.0.0.1:8080/health >/dev/null || exit 1

CMD ["baton-server"]

# -----------------------------------------------------------------------------
# Stage 3: Build Next.js Web workspace (@baton/web)
# -----------------------------------------------------------------------------
FROM node:22-bookworm-slim AS workspace-builder

ENV PNPM_HOME="/pnpm" \
    PATH="/pnpm:$PATH" \
    NEXT_TELEMETRY_DISABLED=1 \
    ELECTRON_SKIP_BINARY_DOWNLOAD=1

RUN corepack enable

WORKDIR /app

# Copy workspace manifests first for deterministic dependency layer caching.
COPY .npmrc package.json pnpm-lock.yaml pnpm-workspace.yaml turbo.json tsconfig.base.json ./
COPY apps/collab/package.json ./apps/collab/package.json
COPY apps/web/package.json ./apps/web/package.json
COPY apps/desktop/package.json ./apps/desktop/package.json
COPY packages/editor/package.json ./packages/editor/package.json
COPY packages/core/package.json ./packages/core/package.json
COPY packages/ui/package.json ./packages/ui/package.json
COPY packages/views/package.json ./packages/views/package.json

RUN pnpm install --frozen-lockfile

COPY packages ./packages
FROM workspace-builder AS collab-builder
COPY apps/collab ./apps/collab
RUN pnpm --filter @baton/collab build

FROM node:22-bookworm-slim AS collab
WORKDIR /app
RUN mkdir /app/state && chown node:node /app/state
COPY --from=collab-builder /app/apps/collab/dist/collab.cjs /app/collab.cjs
USER node
CMD ["node", "/app/collab.cjs"]

FROM workspace-builder AS web-builder
COPY apps/web ./apps/web

ARG BATON_API_URL=http://server:8080
ARG BATON_SERVER_URL=http://server:8080
ARG NEXT_PUBLIC_BATON_REALTIME_URL=""

ENV BATON_API_URL=${BATON_API_URL} \
    BATON_SERVER_URL=${BATON_SERVER_URL} \
    NEXT_PUBLIC_BATON_REALTIME_URL=${NEXT_PUBLIC_BATON_REALTIME_URL}

RUN pnpm --filter @baton/web build

# -----------------------------------------------------------------------------
# Stage 4: Production Next.js Web runtime
# -----------------------------------------------------------------------------
FROM node:22-bookworm-slim AS web

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl \
    && rm -rf /var/lib/apt/lists/* \
    && corepack enable

WORKDIR /app

COPY --from=web-builder --chown=node:node /app /app

ENV NODE_ENV=production \
    NEXT_TELEMETRY_DISABLED=1 \
    HOSTNAME=0.0.0.0 \
    PORT=3000 \
    BATON_API_URL=http://server:8080 \
    BATON_SERVER_URL=http://server:8080

USER node

EXPOSE 3000

HEALTHCHECK --interval=10s --timeout=3s --start-period=15s --retries=5 \
  CMD curl -fsS http://127.0.0.1:3000/login >/dev/null || exit 1

CMD ["pnpm", "--filter", "@baton/web", "exec", "next", "start", "--hostname", "0.0.0.0", "--port", "3000"]
