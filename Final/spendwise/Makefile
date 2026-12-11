# Spendwise — developer tasks.
#
# Everything below assumes a POSIX shell (Linux, macOS or Git Bash on Windows).
# On Windows you can also use the Go commands directly, and scripts/demo.ps1
# instead of scripts/demo.sh.

SHELL := /bin/sh
BASE_URL ?= http://localhost:8080
GO ?= go

.PHONY: help up down restart logs ps build test cover race vet fmt tidy proto migrate migrate-status demo clean

help: ## show this help
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}'

up: ## build images and start the whole stack (db, redis, migrate, auth, ledger, gateway)
	docker compose up -d --build
	@echo "Gateway: $(BASE_URL)/ping   Docs: $(BASE_URL)/docs"

down: ## stop the stack, keep the database volume
	docker compose down

clean: ## stop the stack and delete the database volume
	docker compose down -v

restart: down up ## restart everything

logs: ## follow the application logs
	docker compose logs -f gateway ledger auth

ps: ## show the container state
	docker compose ps

build: ## build the docker images
	docker compose build

test: ## run all unit and HTTP tests
	$(GO) test ./...

cover: ## run tests and write cover.out
	$(GO) test ./... -coverprofile=cover.out -covermode=atomic
	@$(GO) tool cover -func=cover.out | tail -n 1

race: ## run the test suite with the race detector (needs cgo)
	$(GO) test -race ./...

vet: ## static checks
	$(GO) vet ./...

fmt: ## format the sources
	$(GO) fmt ./...

tidy: ## tidy go.mod / go.sum
	$(GO) mod tidy

proto: ## regenerate the gRPC code from proto/ (needs protoc, protoc-gen-go, protoc-gen-go-grpc)
	protoc -I proto \
		--go_out=. --go_opt=module=github.com/spendwise/spendwise \
		--go-grpc_out=. --go-grpc_opt=module=github.com/spendwise/spendwise \
		proto/ledger/v1/ledger.proto proto/auth/v1/auth.proto

migrate: ## apply goose migrations through the migrate container
	docker compose run --rm migrate

migrate-status: ## show the goose status
	docker compose run --rm migrate /app/migrate -cmd status

demo: ## run the end-to-end curl scenario against a running stack
	BASE_URL=$(BASE_URL) bash scripts/demo.sh
