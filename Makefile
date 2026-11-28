ifneq (,$(wildcard .env))
include .env
export
endif

GO ?= go
SQLC_VERSION := v1.31.1

BATON_HOST ?= 127.0.0.1
BATON_PORT ?= 8080
BATON_WEB_PORT ?= 3000
BATON_DB_PORT ?= 5433
BATON_API_URL := http://$(BATON_HOST):$(BATON_PORT)
export BATON_HOST BATON_PORT BATON_WEB_PORT BATON_DB_PORT BATON_API_URL

BATON_DATABASE_URL ?= postgres://baton:baton@127.0.0.1:$(BATON_DB_PORT)/baton?sslmode=disable
BATON_TEST_DATABASE_URL ?= postgres://baton:baton@127.0.0.1:$(BATON_DB_PORT)/postgres?sslmode=disable
export BATON_DATABASE_URL BATON_TEST_DATABASE_URL

.PHONY: db-up db-down db-reset migrate-up migrate-down sqlc server cli test check web-dev up down status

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
	cd server && $(GO) run ./cmd/server

cli:
	cd server && $(GO) build -o bin/baton ./cmd/baton

test:
	cd server && $(GO) test -race ./...

check:
	$(MAKE) test
	pnpm typecheck
	pnpm lint
	pnpm test
	pnpm build
	GO="$(GO)" pnpm test:e2e

web-dev:
	pnpm --filter @baton/web dev

up down status:
	BATON_DEV_GO="$(GO)" node scripts/dev-stack.mjs $@
