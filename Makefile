ifneq (,$(wildcard .env))
include .env
export
endif

GO ?= go
SQLC_VERSION := v1.31.1

BATON_DATABASE_URL ?= postgres://baton:baton@localhost:5433/baton?sslmode=disable
BATON_TEST_DATABASE_URL ?= postgres://baton:baton@localhost:5433/postgres?sslmode=disable
export BATON_DATABASE_URL BATON_TEST_DATABASE_URL

.PHONY: db-up db-down db-reset migrate-up migrate-down sqlc server cli test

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
	cd server && $(GO) test ./...
