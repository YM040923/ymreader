.PHONY: build build-full run dev clean test docker docker-push docker-multiarch frontend all migrate

BINARY=ymreader
EXE=$(BINARY)$(if $(filter Windows_NT,$(OS)),.exe)
MIGRATE_BINARY=ymreader-migrate
override IMAGE_REPO := ghcr.io/ym040923/ymreader
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
BUILD_TIME ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
GIT_COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")

LDFLAGS=-ldflags "-s -w \
	-X main.Version=$(VERSION) \
	-X main.BuildTime=$(BUILD_TIME) \
	-X main.GitCommit=$(GIT_COMMIT)"

# ============================================================
# Build targets
# ============================================================

all: build

# Keep the Go recipe after frontend even under make -j build-full.
build-full: frontend
build build-full:
	go build $(LDFLAGS) -o $(EXE) ./cmd/server

build-linux:
	GOOS=linux GOARCH=amd64 go build $(LDFLAGS) -o $(BINARY)-linux-amd64 ./cmd/server

build-arm64:
	GOOS=linux GOARCH=arm64 go build $(LDFLAGS) -o $(BINARY)-linux-arm64 ./cmd/server

build-all: build build-linux build-arm64

# Static build (CGO_ENABLED=0, for Docker and standalone deployment)
build-static:
	CGO_ENABLED=0 go build $(LDFLAGS) -o $(BINARY) ./cmd/server

# ============================================================
# Run targets
# ============================================================

run: build
	./$(EXE)

dev:
	go run ./cmd/server

# Dev mode with frontend directory (for development with separate frontend)
dev-with-frontend:
	FRONTEND_DIR=./frontend/dist go run ./cmd/server

# ============================================================
# Frontend targets
# ============================================================

frontend:
	cd frontend && npm ci && npm run build:all
	test -s web/dist/index.html

# ============================================================
# Docker targets
# ============================================================

docker:
	docker build \
		--build-arg VERSION=$(VERSION) \
		--build-arg BUILD_TIME=$(BUILD_TIME) \
		--build-arg GIT_COMMIT=$(GIT_COMMIT) \
		-t ymreader:local \
		.

# Explicit release only. Never retag a local build or infer a release from git.
export YMREADER_VERSION
docker-push: docker-multiarch

docker-multiarch:
	@printf '%s\n' "$$YMREADER_VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$$' || \
		{ echo 'Set YMREADER_VERSION=X.Y.Z for a stable release' >&2; exit 1; }
	docker buildx build \
		--platform linux/amd64,linux/arm64 \
		--build-arg VERSION="v$$YMREADER_VERSION" \
		--build-arg BUILD_TIME=$(BUILD_TIME) \
		--build-arg GIT_COMMIT=$(GIT_COMMIT) \
		-t "$(IMAGE_REPO):v$$YMREADER_VERSION" \
		--push \
		.

docker-up:
	docker compose up -d --build

docker-down:
	docker compose down

docker-logs:
	docker compose logs -f

# ============================================================
# Quality targets
# ============================================================

clean:
	rm -f $(BINARY) $(BINARY).exe $(BINARY)-linux-*
	rm -f $(MIGRATE_BINARY) $(MIGRATE_BINARY).exe
	rm -f coverage.out
	go clean

test:
	go test ./... -v -race

test-short:
	go test ./... -short

test-cover:
	go test ./... -race -coverprofile=coverage.out -covermode=atomic
	go tool cover -func=coverage.out
	@echo ""
	@echo "To view HTML coverage report: go tool cover -html=coverage.out"

# ============================================================
# Migration tool
# ============================================================

migrate:
	go build $(LDFLAGS) -o $(MIGRATE_BINARY) ./cmd/migrate

migrate-run: migrate
	./$(MIGRATE_BINARY)

migrate-import: migrate
	@if [ -z "$(FROM)" ]; then \
		echo "Usage: make migrate-import FROM=/path/to/prisma/dev.db"; \
		exit 1; \
	fi
	./$(MIGRATE_BINARY) -import $(FROM)

deps:
	go mod tidy
	go mod download

fmt:
	go fmt ./...
	goimports -w .

lint:
	golangci-lint run ./...

vet:
	go vet ./...

# ============================================================
# Info targets
# ============================================================

version:
	@echo "Version:    $(VERSION)"
	@echo "Build Time: $(BUILD_TIME)"
	@echo "Git Commit: $(GIT_COMMIT)"

info: version
	@echo "Binary:     $(BINARY)"
	@echo "Go Version: $(shell go version)"
	@echo "Platform:   $(shell go env GOOS)/$(shell go env GOARCH)"
