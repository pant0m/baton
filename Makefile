ifneq (,$(wildcard .env))
include .env
export
endif

GO ?= go

BATON_DATABASE_URL ?= postgres://baton:baton@localhost:5433/baton?sslmode=disable
BATON_TEST_DATABASE_URL ?= postgres://baton:baton@localhost:5433/postgres?sslmode=disable
export BATON_DATABASE_URL BATON_TEST_DATABASE_URL

.PHONY: db-up db-down db-reset migrate-up migrate-down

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
