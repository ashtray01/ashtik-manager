# AshTik Manager — developer tasks.
#
# The frontend is compiled first and embedded into the Go binary, so `make
# build` produces a single self-contained executable.

SHELL := /bin/bash
VERSION ?= 0.1.0-beta.1
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w \
	-X github.com/ashtik/ashtik-manager/internal/version.Version=$(VERSION) \
	-X github.com/ashtik/ashtik-manager/internal/version.Commit=$(COMMIT) \
	-X github.com/ashtik/ashtik-manager/internal/version.BuildDate=$(BUILD_DATE)

# Keep memory use predictable on small build hosts.
GO ?= go
GOFLAGS ?= -p=2
NPM ?= npm
IMAGE ?= ashtik-manager:$(VERSION)

.PHONY: help
help:
	@echo "Targets:"
	@echo "  make web        build the Vue frontend into webassets/dist"
	@echo "  make build      build ./bin/ashtik with the embedded frontend"
	@echo "  make run        run the server from ./bin/ashtik on 127.0.0.1:8080"
	@echo "  make dev-web    run the Vite dev server (proxies /api to :8080)"
	@echo "  make test       go tests"
	@echo "  make test-race  go tests with the race detector"
	@echo "  make vet        go vet"
	@echo "  make fmt        gofmt and go mod tidy"
	@echo "  make lint-web   eslint"
	@echo "  make test-web   vitest"
	@echo "  make check      everything CI runs for a pull request"
	@echo "  make docker     build the container image"
	@echo "  make up         docker compose up -d"
	@echo "  make logs       docker compose logs -f"
	@echo "  make down       docker compose down"
	@echo "  make clean      remove build output"

.PHONY: web
web:
	cd web && $(NPM) ci --no-audit --no-fund && $(NPM) run build

.PHONY: build
build: web
	GOFLAGS=$(GOFLAGS) CGO_ENABLED=0 $(GO) build -buildvcs=false -trimpath \
		-ldflags "$(LDFLAGS)" -o bin/ashtik ./cmd/ashtik

.PHONY: run
run: build
	ASHTIK_DATA_DIR=$(CURDIR)/tmp/data \
	ASHTIK_SECRETS_DIR=$(CURDIR)/tmp/secrets \
	ASHTIK_BACKUPS_DIR=$(CURDIR)/tmp/backups \
	ASHTIK_ADDR=127.0.0.1:8080 \
	./bin/ashtik serve

.PHONY: dev-web
dev-web:
	cd web && $(NPM) run dev

.PHONY: test
test:
	GOFLAGS=$(GOFLAGS) $(GO) test ./...

.PHONY: test-race
test-race:
	GOFLAGS=$(GOFLAGS) $(GO) test -race ./...

.PHONY: vet
vet:
	GOFLAGS=$(GOFLAGS) $(GO) vet ./...

.PHONY: fmt
fmt:
	gofmt -w ./cmd ./internal ./migrations ./tests ./webassets
	$(GO) mod tidy

.PHONY: lint-web
lint-web:
	cd web && $(NPM) run lint

.PHONY: test-web
test-web:
	cd web && $(NPM) run test

.PHONY: check
check: vet test lint-web test-web
	cd web && $(NPM) run typecheck && $(NPM) run build

.PHONY: docker
docker:
	docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) \
		--build-arg BUILD_DATE=$(BUILD_DATE) -t $(IMAGE) .

.PHONY: up
up:
	docker compose up -d

.PHONY: logs
logs:
	docker compose logs -f

.PHONY: down
down:
	docker compose down

.PHONY: clean
clean:
	rm -rf bin tmp
	cd web && rm -rf node_modules dist
	find webassets/dist -mindepth 1 ! -name .gitkeep -delete
