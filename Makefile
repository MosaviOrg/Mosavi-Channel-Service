.DEFAULT_GOAL := help


# Baseline for incremental lint. Override it for another baseline branch: make lint BASE=origin/develop
BASE ?= origin/main

.PHONY: help build fmt fmt-check vet lint lint-all lint-fix auto-fix test test-ita test-all check

help: ## Show available targets
	@grep -hE '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) \
		| awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}'

build: ## Build
	go build ./...

fmt: ## Format (in place)
	gofmt -s -w .

fmt-check: ## Format check (fails if any file is not formatted)
	@out=$$(gofmt -s -l .); \
	if [ -n "$$out" ]; then \
		echo "The following files are not formatted, run make fmt:"; echo "$$out"; exit 1; \
	fi

vet: ## go vet
	go vet ./...

lint: ## Lint (only issues introduced relative to $(BASE))
	golangci-lint run --timeout=5m --new-from-rev=$(BASE)

lint-all: ## Lint (whole repository; about 21 existing issues, so failure is expected until they are cleaned up separately)
	golangci-lint run --timeout=5m ./...

lint-fix: ## Lint auto-fix (incremental scope)
	golangci-lint run --timeout=5m --new-from-rev=$(BASE) --fix

auto-fix: fmt lint-fix ## Auto-fix formatting and fixable lint issues

test: ## Unit tests
	go test ./internal/...

test-ita: ## API integration tests (Ryuk disabled to avoid reaper timeouts; -p 1 runs packages serially)
	# All packages share one PG container and schema (ita/util/setup.go uses Reuse:true),
	# and every case starts by truncating the shared tables, so -p 1 (serial) is required.
	TESTCONTAINERS_RYUK_DISABLED=true go test -p 1 ./ita/...

test-all: test test-ita ## All tests

check: fmt-check vet lint test ## Pre-commit check (format -> vet -> lint -> unit tests)

.PHONY: docs-watch
docs-watch: ## Generate docs for the channel subscription stream API (avoids being blocked by generic annotations of existing APIs)
	swag init --generalInfo main.go -o ./docs --parseInternal --parseDependency --tags ChannelSubscriptions
