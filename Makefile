.PHONY: build vet lint test test-int e2e tidy run db-up db-down seed clean docker-build deploy-setup deploy logs help

GO ?= go
PORT ?= 8080
DATABASE_URL ?= postgres://insider:insider@localhost:5433/insider?sslmode=disable

help: ## Show this help
	@awk 'BEGIN {FS = ":.*##"; printf "Usage: make <target>\n\nTargets:\n"} /^[a-zA-Z_-]+:.*?##/ { printf "  %-16s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

build: ## build binary to bin/api (api/ directory collides with default output name)
	@mkdir -p bin
	$(GO) build -o bin/api ./cmd/api

check: ## type-check every package without producing a binary
	$(GO) build ./internal/...
	$(GO) vet ./...

vet: ## go vet ./...
	$(GO) vet ./...

lint: ## golangci-lint run (no-op if not installed)
	@command -v golangci-lint >/dev/null && golangci-lint run || echo "golangci-lint not installed, skipping"

vuln: ## scan dependencies for known CVEs
	@command -v govulncheck >/dev/null || go install golang.org/x/vuln/cmd/govulncheck@latest
	govulncheck ./...

test: ## go test -race -count=1 ./...
	$(GO) test -race -count=1 ./...

test-int: ## integration tests (require local Postgres via `make db-up`)
	DATABASE_URL=$(DATABASE_URL) $(GO) test -tags=integration -race -count=1 ./internal/storage/postgres/...

e2e: ## end-to-end smoke against a running instance (URL=http://... defaults to localhost)
	./scripts/e2e.sh

tidy: ## go mod tidy
	$(GO) mod tidy

run: ## run the api locally (needs DATABASE_URL)
	DATABASE_URL=$(DATABASE_URL) PORT=$(PORT) $(GO) run ./cmd/api

db-up: ## start local Postgres in docker
	docker compose -f deploy/docker-compose.yaml up -d postgres

db-down: ## stop local Postgres
	docker compose -f deploy/docker-compose.yaml down

seed: ## seed teams into local Postgres
	psql "$(DATABASE_URL)" -f scripts/seed.sql

clean: ## remove build artifacts
	rm -rf bin/ coverage.out

docker-build: ## build the container image locally
	docker build -t insider-api:$$(git rev-parse --short HEAD 2>/dev/null || echo dev) -f deploy/Dockerfile .

deploy-setup: ## one-time GCP setup (requires PROJECT_ID env)
	./deploy/cloudrun/setup.sh

deploy: ## build, push, deploy to Cloud Run (requires PROJECT_ID + DATABASE_URL env)
	./deploy/cloudrun/deploy.sh

logs: ## tail Cloud Run logs (override REGION=... if your service lives elsewhere)
	gcloud run services logs read insider-api --region=$${REGION:-europe-west3} --limit=100

seed-docker: ## seed teams through the running compose Postgres (no host psql needed)
	docker compose -f deploy/docker-compose.yaml exec -T -e PGPASSWORD=insider postgres \
		psql -U insider -d insider < scripts/seed.sql
