BIN := bin/museion
MIN_COVERAGE := 65 # percent of all statements; raise it as coverage grows

.DEFAULT_GOAL := help
.PHONY: help start build lint lint-modules vuln tidy-check test cover-check loadtest migrate-up migrate-down

help: ## Show the available targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*## "}; {printf "  %-14s %s\n", $$1, $$2}'

start: ## Run the server (reads .env)
	go run .

build: ## Build the server binary into bin/
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o $(BIN) .

lint: lint-modules vuln ## gofmt, go vet, module boundaries, govulncheck and golangci-lint, like CI
	@test -z "$$(gofmt -l .)" || { echo "gofmt needed on:"; gofmt -l .; exit 1; }
	go vet ./...
	@if command -v golangci-lint >/dev/null; then golangci-lint run ./...; \
	else echo "golangci-lint not installed, skipped (see https://golangci-lint.run)"; fi

lint-modules: ## Fail if a module imports another module outside its api package
	@./scripts/check-modules.sh

vuln: ## Fail if a dependency or the Go version has a known vulnerability
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...

tidy-check: ## Fail if go.mod/go.sum are not tidy
	go mod tidy
	git diff --exit-code go.mod go.sum

test: ## Run tests with the race detector and write coverage.out
	go test ./... -race -coverprofile=coverage.out

cover-check: test ## Run the tests and fail if total coverage is below MIN_COVERAGE
	@go tool cover -func=coverage.out | awk -v min=$(MIN_COVERAGE) ' \
		/^total:/ { found = 1; total = $$3 + 0 } \
		END { \
			if (!found) { print "no total in coverage.out"; exit 1 } \
			printf "total coverage: %.1f%% (minimum %s%%)\n", total, min; \
			exit total < min \
		}'

loadtest: ## Run the load tests (build tag loadtest)
	go test ./... -tags=loadtest -run 'Load' -timeout 20m

migrate-up: ## Apply all pending migrations to the .env database
	go run ./cmd/migrate up

migrate-down: ## Roll back the last migration (N=3 for the last 3)
	go run ./cmd/migrate down $(or $(N),1)
