BIN := bin/museion
MIN_COVERAGE := 65 # percent of all statements; raise it as coverage grows
MIN_FUNC_COVERAGE := 50 # percent of each function, like Qodana's GoCoverageInspection
DEADCODE := golang.org/x/tools/cmd/deadcode@v0.53.0 # same version as in tools/go.mod
PROMETHEUS := prom/prometheus:v3.17.0

.DEFAULT_GOAL := help
.PHONY: help start build lint lint-modules lint-tree lint-deploy test-scripts deadcode vuln tidy-check test cover-check loadtest alerts smoke install-test migrate-up migrate-down

help: ## Show the available targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*## "}; {printf "  %-14s %s\n", $$1, $$2}'

start: ## Run the server (reads .env)
	go run .

build: ## Build the server binary into bin/
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o $(BIN) .

lint: lint-modules lint-tree lint-deploy test-scripts deadcode vuln ## gofmt, go vet, module boundaries, project tree, deploy files, scripts, dead code, govulncheck and golangci-lint, like CI
	@test -z "$$(gofmt -l .)" || { echo "gofmt needed on:"; gofmt -l .; exit 1; }
	go vet ./...
	@if command -v golangci-lint >/dev/null; then golangci-lint run ./...; \
	else echo "golangci-lint not installed, skipped (see https://golangci-lint.run)"; fi

lint-modules: ## Fail if a module imports another module outside its api package
	@./scripts/check-modules.sh

lint-tree: ## Fail if the project tree in docs/reference/architecture.md does not match the packages
	@./scripts/check-tree.sh

lint-deploy: ## Check the compose files, the Dockerfile and the workflows
	@./scripts/check-deploy.sh

test-scripts: ## Test the scripts of the release notes
	@./scripts/release-notes_test.sh

deadcode: ## Fail if a function is used by neither the commands nor the tests
	@out=$$(go run $(DEADCODE) -test ./...) || exit 1; \
	test -z "$$out" || { echo "$$out"; exit 1; }

vuln: ## Fail if a dependency or the Go version has a known vulnerability
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...

tidy-check: ## Fail if go.mod/go.sum are not tidy
	go mod tidy
	git diff --exit-code go.mod go.sum

# -coverpkg counts what a test runs in other packages too. Every package then reports
# every block, so awk adds them up: Qodana also reads coverage.out. dbtest and
# apitest are left out: they only help tests, and most of dbtest runs on one database at a time.
test: ## Run tests with the race detector and write coverage.out
	go test ./... -race -coverpkg=$$(go list ./... | grep -Ev '/(api|db)test$$' | paste -sd, -) -coverprofile=coverage.out
	@awk 'NR == 1 { print; next } { n[$$1 " " $$2] += $$3 } \
		END { for (block in n) print block, n[block] | "sort" }' coverage.out > coverage.out.tmp
	@mv coverage.out.tmp coverage.out

cover-check: test ## Run the tests and fail if the total or a function has too little coverage
	@go tool cover -func=coverage.out | awk -v min=$(MIN_COVERAGE) -v min_func=$(MIN_FUNC_COVERAGE) ' \
		/^total:/ { found = 1; total = $$3 + 0; next } \
		$$3 + 0 < min_func { low = 1; printf "%s %s: %s covered (minimum %s%%)\n", $$1, $$2, $$3, min_func } \
		END { \
			if (!found) { print "no total in coverage.out"; exit 1 } \
			printf "total coverage: %.1f%% (minimum %s%%)\n", total, min; \
			exit total < min || low \
		}'

loadtest: ## Run the load tests (build tag loadtest)
	go test ./... -tags=loadtest -run 'Load' -timeout 20m

alerts: ## Check the Prometheus alert rules and run their tests
	docker run --rm -v "$(CURDIR)/deploy/prometheus:/rules:ro" -w /rules --entrypoint promtool $(PROMETHEUS) check rules alerts.yml
	docker run --rm -v "$(CURDIR)/deploy/prometheus:/rules:ro" -w /rules --entrypoint promtool $(PROMETHEUS) test rules alerts_test.yml

smoke: ## Build the image and check it with the compose files (DB=postgres or mysql)
	docker build --pull -t museion:smoke .
	./scripts/smoke.sh museion:smoke $(or $(DB),sqlite)

# The image is built by whoever runs this, as CI does.
install-test: ## Run the installer against Docker; needs the image ghcr.io/luishbarros/go-museion:install-test
	go test ./internal/installer -tags=installtest -run TestInstall -count=1 -parallel 3 -timeout 15m -v

migrate-up: ## Apply all pending migrations to the .env database
	go run ./cmd/migrate up

migrate-down: ## Roll back the last migration (N=3 for the last 3)
	go run ./cmd/migrate down $(or $(N),1)

.PHONY: web web-dev web-check
web: ## Build browser assets before make build
	cd web && npm ci && npm run build

web-dev: ## Run Vite with an API proxy to localhost:8000
	cd web && npm run dev

web-check: ## Verify API types, lint (also of the manual), tests and compressed bundle sizes
	cd web && npm ci && npm ci --prefix tools && npm run types
	git diff --exit-code -- web/src/api/schema.d.ts
	cd web && npm run check
	cd manual && ../web/node_modules/.bin/biome check .

.PHONY: manual manual-check manual-serve manual-shots
manual: ## Build the manual into manual/dist; fails on a broken link or a missing picture
	cd manual && npm ci --ignore-scripts && npm run build

manual-check: ## Fail if a page of the manual or the reference names a route that does not exist
	node manual/check.mjs

manual-serve: ## Show the built manual on http://localhost:8080
	cd manual && npm run serve

manual-shots: ## Take the pictures of the manual again (needs make web build, and Playwright's Chromium)
	node manual/shots.mjs
