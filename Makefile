.PHONY: check check-fast fmt lint test build clean tools

# Pinned so every checkout and CI run lints identically. Bump this line to
# upgrade; the stamp file below makes the next `make` reinstall.
GOLANGCI_VERSION := v2.12.2

BIN     := $(CURDIR)/bin
LINT    := $(BIN)/golangci-lint
STAMP   := $(BIN)/.golangci-$(GOLANGCI_VERSION)

# The linter lives in ./bin rather than as a go.mod tool directive, because a
# tool directive drags golangci-lint's entire dependency tree into this module's
# go.mod as ~200 indirect requirements. Keeping it out means go.mod says what
# klyft actually depends on, which is one library.
$(STAMP):
	@rm -f $(LINT) $(BIN)/.golangci-*
	@mkdir -p $(BIN)
	GOBIN=$(BIN) go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_VERSION)
	@touch $@

tools: $(STAMP)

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
