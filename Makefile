# Development commands. Run `make help` for the list.
SHELL := /bin/bash
-include .env
export

GO ?= go
PKGS := ./...

.PHONY: help fmt fmt-check vet test test-race test-integration test-e2e check db-up db-down db-reset migrate run build demo bench clean

help: ## list targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-18s %s\n", $$1, $$2}'

fmt: ## format all Go files
	gofmt -w .

fmt-check: ## fail if any file is not gofmt-formatted
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "not formatted:"; echo "$$out"; exit 1; fi

vet: ## go vet
	$(GO) vet $(PKGS)

test: ## unit tests (DB tests skip unless ONG_TEST_DATABASE_URL is set)
	$(GO) test $(PKGS)

test-race: ## unit tests with the race detector
	$(GO) test -race $(PKGS)

test-integration: ## integration tests against PostgreSQL (needs make db-up)
	ONG_REQUIRE_DB=1 $(GO) test -race -count=1 -v ./tests/integration/... ./internal/app/runtime/...

test-e2e: ## build binaries, run server + CLI, restart, inspect (needs make db-up)
	ONG_REQUIRE_DB=1 $(GO) test -count=1 -v ./tests/e2e/...

check: fmt-check vet test-race ## local quality gate

db-up: ## start local PostgreSQL and wait until healthy
	docker compose up -d --wait postgres

db-down: ## stop local PostgreSQL (keeps data)
	docker compose down

db-reset: ## DESTRUCTIVE: delete the local database volume
	@read -p "Delete the local ong PostgreSQL volume? [y/N] " a && [ "$$a" = y ]
	docker compose down -v

migrate: ## apply migrations to ONG_DATABASE_URL
	$(GO) run ./cmd/ong migrate

run: ## run ong-server with the co-located worker
	$(GO) run ./cmd/ong-server

build: ## build bin/ong and bin/ong-server
	$(GO) build -trimpath -o bin/ ./cmd/...

demo: ## create a scripted swarm against a running server and show the result
	$(GO) run ./cmd/ong demo --fixture scripted-single

bench: ## benchmarks (domain replay only so far)
	$(GO) test -run '^$$' -bench . -benchmem $(PKGS)

clean: ## remove build output
	rm -rf bin
