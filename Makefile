# DeploySentinel Makefile
# ----------------------

# Module and binary
MODULE       := github.com/deploysentinel/deploysentinel
BINARY_NAME  := deploysentinel
CMD_PKG      := ./cmd/deploysentinel

# Directories
BIN_DIR      := ./bin
COVERAGE_OUT := coverage.out

# Go toolchain
GO           := go
GOBIN        ?= $(shell $(GO) env GOPATH)/bin
GOFMT        := gofmt
GOIMPORTS    := goimports
GOLINT       := golangci-lint

# Version injection
VERSION      ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
COMMIT       ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")
DATE         ?= $(shell date -u '+%Y-%m-%dT%H:%M:%SZ')

LDFLAGS      := -s -w \
	-X main.version=$(VERSION) \
	-X main.commit=$(COMMIT) \
	-X main.date=$(DATE)

# ----------------------
# Targets
# ----------------------

.PHONY: all build test test-coverage lint fmt vet clean install mod-tidy check

## all: Default target - clean, check, build
all: clean check build

## build: Compile the binary into bin/
build:
	@echo "==> Building $(BINARY_NAME)..."
	@mkdir -p $(BIN_DIR)
	$(GO) build -ldflags '$(LDFLAGS)' -o $(BIN_DIR)/$(BINARY_NAME) $(CMD_PKG)

## test: Run all tests with race detection and coverage
test:
	@echo "==> Running tests..."
	$(GO) test -race -coverprofile=$(COVERAGE_OUT) -covermode=atomic ./...

## test-coverage: Run tests and open coverage report in browser
test-coverage: test
	@echo "==> Opening coverage report..."
	$(GO) tool cover -html=$(COVERAGE_OUT)

## lint: Run golangci-lint
lint:
	@echo "==> Running linter..."
	$(GOLINT) run ./...

## fmt: Format code with gofmt and goimports
fmt:
	@echo "==> Formatting code..."
	$(GOFMT) -w -s .
	$(GOIMPORTS) -w -local $(MODULE) .

## vet: Run go vet
vet:
	@echo "==> Running go vet..."
	$(GO) vet ./...

## clean: Remove build artifacts
clean:
	@echo "==> Cleaning..."
	@rm -rf $(BIN_DIR)
	@rm -f $(COVERAGE_OUT)

## install: Install binary to GOPATH/bin
install:
	@echo "==> Installing $(BINARY_NAME) to $(GOBIN)..."
	$(GO) install -ldflags '$(LDFLAGS)' $(CMD_PKG)

## mod-tidy: Tidy and verify module dependencies
mod-tidy:
	@echo "==> Tidying modules..."
	$(GO) mod tidy
	$(GO) mod verify

## check: Full pre-commit check (fmt + vet + lint + test)
check: fmt vet lint test
