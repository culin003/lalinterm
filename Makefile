SHELL := /bin/bash

MODULE := github.com/cooper/lalinterm
APP := lalinterm
BIN_DIR := bin
COVERAGE_MIN ?= 80
GO ?= go
WAILS ?= wails3
NPM ?= npm

.PHONY: all fmt fmt-check vet lint test test-race test-shuffle test-stress test-integration \
	cover audit frontend-install frontend frontend-lint frontend-test \
	verify build dev clean

all: verify

## Formatting

fmt:
	gofmt -w .
	goimports -local $(MODULE) -w .

fmt-check:
	@files="$$(gofmt -l .)"; \
	if [ -n "$$files" ]; then echo "gofmt required:"; echo "$$files"; exit 1; fi
	@files="$$(goimports -local $(MODULE) -l .)"; \
	if [ -n "$$files" ]; then echo "goimports required:"; echo "$$files"; exit 1; fi

## Static analysis

vet:
	$(GO) vet ./...

lint: fmt-check vet
	golangci-lint run

audit:
	govulncheck ./...

## Tests

test:
	$(GO) test -count=1 ./...

test-race:
	$(GO) test -race -count=1 ./...

test-shuffle:
	$(GO) test -shuffle=on -count=1 ./...

test-stress:
	$(GO) test -race -count=10 -timeout=15m ./internal/...
	$(GO) test -run='^$$' -bench=. -benchmem ./internal/...

test-integration:
	$(GO) test -tags integration -count=1 ./...

cover:
	$(GO) test -covermode=atomic -coverprofile=coverage.out ./internal/...
	@go tool cover -func=coverage.out | tail -1
	@total="$$(go tool cover -func=coverage.out | awk '/^total:/ {gsub(/%/, "", $$3); print $$3}')"; \
	awk -v total="$$total" -v min="$(COVERAGE_MIN)" 'BEGIN { \
		if (total + 0 < min + 0) { \
			printf "coverage %.1f%% is below %.0f%%\n", total, min; \
			exit 1; \
		} \
	}'

## Frontend

frontend-install:
	cd frontend && $(NPM) install

frontend:
	cd frontend && $(NPM) run build

frontend-lint:
	cd frontend && $(NPM) run lint && $(NPM) run format

frontend-test:
	cd frontend && $(NPM) run test

## Build

build:
	$(WAILS) build

dev:
	$(WAILS) dev

## Aggregate gate

verify: fmt-check lint test test-race test-shuffle cover audit \
	frontend-lint frontend-test frontend
	@echo "verify: all checks passed"

clean:
	rm -rf $(BIN_DIR) coverage.out frontend/dist
