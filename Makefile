.PHONY: check check-fast fmt lint test build clean tools css css-watch

# Pinned so every checkout and CI run lints identically. Bump these to upgrade;
# the stamp files below make the next `make` reinstall.
GOLANGCI_VERSION := v2.12.2
TAILWIND_VERSION := v4.3.3

BIN      := $(CURDIR)/bin
LINT     := $(BIN)/golangci-lint
STAMP    := $(BIN)/.golangci-$(GOLANGCI_VERSION)
TAILWIND := $(BIN)/tailwindcss
TWSTAMP  := $(BIN)/.tailwind-$(TAILWIND_VERSION)

CSS_IN  := internal/web/assets/app.src.css
CSS_OUT := internal/web/assets/app.css

# The linter lives in ./bin rather than as a go.mod tool directive, because a
# tool directive drags golangci-lint's entire dependency tree into this module's
# go.mod as ~200 indirect requirements. Keeping it out means go.mod says what
# klyft actually depends on, which is one library.
$(STAMP):
	@rm -f $(LINT) $(BIN)/.golangci-*
	@mkdir -p $(BIN)
	GOBIN=$(BIN) go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_VERSION)
	@touch $@

# The standalone Tailwind binary, so the build needs no Node toolchain and a
# checkout needs nothing installed.
$(TWSTAMP):
	@rm -f $(TAILWIND) $(BIN)/.tailwind-*
	@mkdir -p $(BIN)
	curl -sSL -o $(TAILWIND) \
	  https://github.com/tailwindlabs/tailwindcss/releases/download/$(TAILWIND_VERSION)/tailwindcss-linux-x64
	@chmod +x $(TAILWIND)
	@touch $@

tools: $(STAMP) $(TWSTAMP)

# CSS is committed, because the Go binary embeds it and a checkout should build
# without downloading anything.
css: $(TWSTAMP)
	$(TAILWIND) -i $(CSS_IN) -o $(CSS_OUT) --minify

css-watch: $(TWSTAMP)
	$(TAILWIND) -i $(CSS_IN) -o $(CSS_OUT) --watch

# The gate. Run this before every commit.
check: fmt lint test

# While iterating. Skips the slower whole-repo lint pass.
check-fast: fmt
	go vet ./...
	go test ./...

fmt: $(STAMP)
	$(LINT) fmt ./...

lint: $(STAMP)
	$(LINT) run ./...

test:
	go test ./...

build:
	go build -o klyft ./cmd/klyft

clean:
	rm -f klyft
	go clean -testcache
