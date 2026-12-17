BIN := bin/museion

.DEFAULT_GOAL := help
.PHONY: help start build lint migrate-up migrate-down

help: ## Show the available targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*## "}; {printf "  %-14s %s\n", $$1, $$2}'

start: ## Run the server (reads .env)
	go run .

build: ## Build the server binary into bin/
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o $(BIN) .

lint: ## gofmt, go vet and golangci-lint, like CI
	@test -z "$$(gofmt -l .)" || { echo "gofmt needed on:"; gofmt -l .; exit 1; }
	go vet ./...
	@if command -v golangci-lint >/dev/null; then golangci-lint run ./...; \
	else echo "golangci-lint not installed, skipped (see https://golangci-lint.run)"; fi

migrate-up: ## Apply all pending migrations to the .env database
	go run ./cmd/migrate up

migrate-down: ## Roll back the last migration (N=3 for the last 3)
	go run ./cmd/migrate down $(or $(N),1)
