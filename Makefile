# .env supplies defaults. A variable already set in the environment keeps its
# value, so `BATON_TEST_DATABASE_URL=... make test` uses the given database.
ifneq (,$(wildcard .env))
dotenv_kept := $(foreach v,$(shell sed -n 's/^\([A-Za-z_][A-Za-z0-9_]*\)=.*/\1/p' .env),$(if $(filter environment,$(origin $(v))),$(v)))
$(foreach v,$(dotenv_kept),$(eval dotenv_env_$(v) := $$(value $(v))))
include .env
$(foreach v,$(dotenv_kept),$(eval $(v) = $$(dotenv_env_$(v))))
export
unexport dotenv_kept $(addprefix dotenv_env_,$(dotenv_kept))
endif

GO ?= go
SQLC_VERSION := v1.31.1
VERSION ?= 0.1.0
COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null)
LDFLAGS := -s -w -X baton/server/internal/buildinfo.Version=$(VERSION) -X baton/server/internal/buildinfo.Commit=$(COMMIT)

BATON_HOST ?= 127.0.0.1
BATON_PORT ?= 8080
BATON_WEB_PORT ?= 3000
BATON_DB_PORT ?= 5433
BATON_API_URL := http://$(BATON_HOST):$(BATON_PORT)
export BATON_HOST BATON_PORT BATON_WEB_PORT BATON_DB_PORT BATON_API_URL

BATON_DATABASE_URL ?= postgres://baton:baton@127.0.0.1:$(BATON_DB_PORT)/baton?sslmode=disable
BATON_TEST_DATABASE_URL ?= postgres://baton:baton@127.0.0.1:$(BATON_DB_PORT)/postgres?sslmode=disable
export BATON_DATABASE_URL BATON_TEST_DATABASE_URL

.PHONY: db-up db-down db-reset migrate-up migrate-down sqlc server cli cli-dist desktop-build desktop-dist release-dist update test check web-dev up down status

db-up:
	docker compose up -d --wait postgres

db-down:
	docker compose stop postgres

db-reset:
	docker compose down --volumes
	docker compose up -d --wait postgres

migrate-up:
	cd server && $(GO) run ./cmd/migrate up

migrate-down:
	cd server && $(GO) run ./cmd/migrate down

sqlc:
	cd server && $(GO) run github.com/sqlc-dev/sqlc/cmd/sqlc@$(SQLC_VERSION) generate

server:
	cd server && $(GO) run -ldflags "$(LDFLAGS)" ./cmd/server

cli:
	cd server && $(GO) build -ldflags "$(LDFLAGS)" -o bin/baton ./cmd/baton

cli-dist:
	mkdir -p server/bin/dist
	cd server && \
		if ! $(GO) mod verify >/dev/null 2>&1; then export GOMODCACHE="$${TMPDIR:-/tmp}/baton-gomodcache"; fi && \
		CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/dist/baton-darwin-arm64 ./cmd/baton && \
		CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/dist/baton-darwin-amd64 ./cmd/baton && \
		CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/dist/baton-linux-amd64 ./cmd/baton && \
		CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/dist/baton-linux-arm64 ./cmd/baton && \
		CGO_ENABLED=0 GOOS=windows GOARCH=amd64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/dist/baton-windows-amd64.exe ./cmd/baton && \
		CGO_ENABLED=0 GOOS=windows GOARCH=arm64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/dist/baton-windows-arm64.exe ./cmd/baton

desktop-build:
	pnpm --filter @baton/desktop build

desktop-dist:
	$(MAKE) cli-dist
	pnpm --filter @baton/desktop dist

release-dist:
	GO="$(GO)" VERSION="$(VERSION)" node scripts/build-release.mjs

update:
	GO="$(GO)" node scripts/self-update.mjs $(ARGS)

test:
	cd server && $(GO) test -race -timeout 20m ./...

check:
	$(MAKE) test
	pnpm typecheck
	pnpm lint
	pnpm test
	BATON_API_URL="http://$(BATON_HOST):$${BATON_E2E_SERVER_PORT:-18080}" pnpm build
	GO="$(GO)" BATON_E2E_SKIP_BUILD=1 pnpm test:e2e

web-dev:
	pnpm --filter @baton/web dev

up down status:
	BATON_DEV_GO="$(GO)" node scripts/dev-stack.mjs $@

.PHONY: collab-dev
collab-dev:
	pnpm --filter @baton/collab dev
