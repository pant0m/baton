ifneq (,$(wildcard .env))
include .env
export
endif

GO ?= go

.PHONY: db-up db-down db-reset

db-up:
	docker compose up -d --wait postgres

db-down:
	docker compose stop postgres

db-reset:
	docker compose down --volumes
	docker compose up -d --wait postgres
