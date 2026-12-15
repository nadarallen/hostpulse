BINARY := bin/hostpulse
PKG := github.com/nadarallen/hostpulse/internal/buildinfo

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)

LDFLAGS := -s -w -X $(PKG).Version=$(VERSION) -X $(PKG).Commit=$(COMMIT)

export PATH := $(PATH):$(shell go env GOPATH)/bin

.DEFAULT_GOAL := help

.PHONY: help build test race vet fmt lint ci run check docker clean

help: ## Show available targets
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-10s %s\n", $$1, $$2}'

build: ## Build static Linux binary
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/hostpulse

test: ## Run unit tests
	go test ./...

race: ## Run unit tests with the race detector
	go test -race ./...

vet: ## Run go vet
	go vet ./...

fmt: ## Check Go formatting (fails if gofmt -l lists files)
	@out="$$(gofmt -l .)"; \
	if [ -n "$$out" ]; then \
		echo "Unformatted files:"; \
		echo "$$out"; \
		exit 1; \
	fi

lint: ## Run golangci-lint
	golangci-lint run

ci: fmt vet lint race ## Run all CI checks (fmt, vet, lint, race)

run: build ## Build and run the exporter
	./$(BINARY) serve

check: build ## Build and run a one-shot health check
	./$(BINARY) check

docker: ## Build container image
	docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) -t hostpulse:$(VERSION) .

clean: ## Remove build artifacts
	rm -rf bin/ dist/ coverage.out coverage.html
