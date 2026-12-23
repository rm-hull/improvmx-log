GO ?= go
GOLANGCI_LINT ?= golangci-lint
GOFUMPT ?= gofumpt
NPM ?= npm
BINARY := improvmx-log
TAILWIND_VERSION := $(shell sed -n '1p' tools/tailwind.version)

.PHONY: build test lint fmt vet ci tools css css-check clean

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

ci: fmt vet lint test css-check

css: node_modules/.bin/tailwindcss
	$(NPM) exec --yes --package=@tailwindcss/cli@$(TAILWIND_VERSION) -- tailwindcss --input internal/web/assets/tailwind.css --output internal/web/static/app.css --minify

node_modules/.bin/tailwindcss: package.json package-lock.json tools/tailwind.version
	$(NPM) ci --no-audit --no-fund

css-check: css
	git diff --exit-code -- internal/web/static/app.css

tools:
	$(GO) install mvdan.cc/gofumpt@latest
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest

clean:
	rm -f $(BINARY)