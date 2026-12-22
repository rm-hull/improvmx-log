GO ?= go
GOLANGCI_LINT ?= golangci-lint
GOFUMPT ?= gofumpt
BINARY := improvmx-log

.PHONY: build test lint fmt vet ci tools clean

build:
	$(GO) build -o $(BINARY) .

test:
	$(GO) test -race ./...

lint:
	$(GOLANGCI_LINT) run

fmt:
	$(GOFUMPT) -w .

vet:
	$(GO) vet ./...

ci: fmt vet lint test

tools:
	$(GO) install mvdan.cc/gofumpt@latest
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest

clean:
	rm -f $(BINARY)