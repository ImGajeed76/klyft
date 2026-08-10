.PHONY: check check-fast fmt lint dead prose xref static test race test-root lint-docs \
        build clean tools css css-watch icons

# Pinned so every checkout and CI run lints identically. Bump these to upgrade;
# the stamp files below make the next `make` reinstall.
GOLANGCI_VERSION := v2.12.2
TAILWIND_VERSION := v4.3.3
DEADCODE_VERSION := v0.48.0
GO_IMAGE := 1.26

BIN      := $(CURDIR)/bin
LINT     := $(BIN)/golangci-lint
STAMP    := $(BIN)/.golangci-$(GOLANGCI_VERSION)
TAILWIND := $(BIN)/tailwindcss
TWSTAMP  := $(BIN)/.tailwind-$(TAILWIND_VERSION)
DEADCODE := $(BIN)/deadcode
DCSTAMP  := $(BIN)/.deadcode-$(DEADCODE_VERSION)

CSS_IN  := internal/web/assets/app.src.css
CSS_OUT := internal/web/assets/app.css

# The linter lives in ./bin rather than as a go.mod tool directive, because a
# tool directive drags golangci-lint's entire dependency tree into this module's
# go.mod as ~200 indirect requirements. Keeping it out means go.mod lists what
# klyft depends on and nothing else.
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

# Reachability, which the linter cannot answer: its `unused` check works within
# a package, so anything exported stays "used" the moment a sibling package
# could call it, whether or not one does.
$(DCSTAMP):
	@rm -f $(DEADCODE) $(BIN)/.deadcode-*
	@mkdir -p $(BIN)
	GOBIN=$(BIN) go install golang.org/x/tools/cmd/deadcode@$(DEADCODE_VERSION)
	@touch $@

tools: $(STAMP) $(TWSTAMP) $(DCSTAMP)

# Regenerate the icon table from upstream Lucide.
#
# The result is committed, so a checkout builds with no network. Run this only
# to pick up new icons; the output is generated, never hand-edited.
ICONS_OUT := internal/web/icondata/lucide.tsv

icons:
	@tmp=$$(mktemp -d) && \
	git clone --depth 1 --filter=blob:none --sparse \
	  https://github.com/lucide-icons/lucide.git $$tmp/lucide >/dev/null 2>&1 && \
	git -C $$tmp/lucide sparse-checkout set icons >/dev/null 2>&1 && \
	mkdir -p $$(dirname $(ICONS_OUT)) && \
	for f in $$tmp/lucide/icons/*.svg; do \
	  name=$$(basename $$f .svg); \
	  inner=$$(tr '\n' ' ' < $$f | sed -e 's/.*<svg[^>]*>//' -e 's|</svg>.*||' \
	    -e 's/  */ /g' -e 's/^ //' -e 's/ $$//'); \
	  printf '%s\t%s\n' "$$name" "$$inner"; \
	done > $(ICONS_OUT) && \
	rm -rf $$tmp && \
	echo "wrote $$(wc -l < $(ICONS_OUT)) icons to $(ICONS_OUT)"

# CSS is committed, because the Go binary embeds it and a checkout should build
# without downloading anything.
css: $(TWSTAMP)
	$(TAILWIND) -i $(CSS_IN) -o $(CSS_OUT) --minify

css-watch: $(TWSTAMP)
	$(TAILWIND) -i $(CSS_IN) -o $(CSS_OUT) --watch

# The gate. Run this before every commit.
check: fmt lint dead prose xref static test race

# While iterating. Skips the slower whole-repo lint pass.
check-fast: fmt
	go vet ./...
	go test ./...

fmt: $(STAMP)
	$(LINT) fmt ./...

lint: $(STAMP)
	$(LINT) run ./...

# Code nothing reaches. `unused` cannot answer this: it works within a package,
# so an exported orphan reads as used.
#
# Functions only. A method with no callers is not reported, because satisfying
# an interface is a call this analysis cannot rule out, so an orphaned method
# still has to be found by reading.
#
# Tests count as entry points, or every helper written for one reads as dead.
# deadcode reports and still exits 0, so the gate is what judges the output.
dead: $(DCSTAMP)
	@out=$$($(DEADCODE) -test ./...); \
	  if [ -n "$$out" ]; then \
	    echo "$$out"; \
	    echo "unreachable: delete it, or wire it up"; \
	    exit 1; \
	  fi

test:
	go test ./...

# klyft runs a submitted klyft in its own goroutine, serves other requests while
# it does, and swaps the whole config under readers on reload. None of that is
# visible to the linter, and a race is the one class of bug that passes every
# other check and then only shows up on someone else's machine.
#
# Part of the gate rather than a separate target: it is seconds once the
# instrumented build is cached, and a check nobody remembers to run is not one.
race:
	go test -race ./...

# An em or en dash is banned everywhere klyft writes, in prose and in code
# comments alike, and they are the banned characters with no legitimate use: a
# double hyphen is a CLI flag, a CSS custom property and a mermaid arrow.
#
# Two exemptions. AGENTS.md has to name the character to forbid it, and
# tools/docslint carries somebody else's source verbatim plus its installed
# packages, so its punctuation is not ours to fix.
prose:
	@! grep -rnP --binary-files=without-match \
	    --exclude-dir=.git --exclude-dir=bin --exclude-dir=tmp \
	    --exclude=AGENTS.md --exclude-dir=docslint \
	    '[\x{2013}\x{2014}]' . \
	  || { echo "an em or en dash is banned; see AGENTS.md"; exit 1; }

# Comments here point at the test that pins the thing being described, about
# fifty times, and a rename turns one into a name that no longer exists. The
# comment still reads as though it were true, which is the failure mode: a
# reader goes looking, finds nothing, and cannot tell whether the test was
# renamed or the guarantee was dropped.
#
# Comment lines only, so a type or variable named TestFoo is not mistaken for a
# reference. Test with a capital after it, so the plain word Tests is not.
xref:
	@defined=$$(grep -rh --include='*_test.go' --exclude-dir=bin --exclude-dir=tmp \
	     -oE '^func Test[A-Za-z0-9_]+' . | sed 's/^func //' | sort -u); \
	 missing=$$(grep -rh --include='*.go' --exclude-dir=bin --exclude-dir=tmp \
	     -E '^[[:space:]]*//' . \
	   | grep -ohE '\bTest[A-Z][A-Za-z0-9_]*' | sort -u \
	   | while read -r name; do \
	       printf '%s\n' "$$defined" | grep -qx "$$name" || echo "$$name"; \
	     done); \
	 if [ -n "$$missing" ]; then \
	   echo "$$missing"; \
	   echo "a comment names a test that does not exist; rename it or drop it"; \
	   exit 1; \
	 fi

# klyft's docs are docomd, and the only way to know a doco parses into the shape
# its author meant is to parse it the way docolin does. tools/docslint carries a
# snapshot of docolin's own parser for exactly that; see its SOURCE.md.
#
# Deliberately not part of `check`: it needs bun and an install, and the gate has
# to stay runnable with nothing but Go. A check that skips when its tool is
# missing is worse than none, because it reports green having looked at nothing.
lint-docs:
	cd tools/docslint && bun install --frozen-lockfile && bun run check.ts

# `klyft install` creates a system account and writes into /etc and
# /usr/local/bin, so it cannot run on the machine you are working on. A
# container is disposable, so it can.
#
# Deliberately not part of `check`: it needs podman and pulls an image, and the
# gate has to stay fast enough to run constantly.
test-root:
	podman run --rm -v "$(CURDIR)":/src:ro,Z \
	  -e KLYFT_ROOT_TESTS=1 -e GOFLAGS=-buildvcs=false \
	  docker.io/library/golang:$(GO_IMAGE) \
	  sh -c 'cp -a /src /build && cd /build && go test ./internal/service/ -v'

# CGO_ENABLED=0 because the binary is meant to be copied onto a server and run.
# Left on, Go's net package resolves DNS through the host's libc, so the build
# links libresolv and stops being the single static binary this promises to be.
build:
	CGO_ENABLED=0 go build -o klyft ./cmd/klyft

# The promise is a binary that runs wherever it is copied, so it is worth
# checking rather than assuming: a dependency pulling in cgo would break it
# quietly, and only on whichever machine lacked the library.
#
# The tidy check is here because go.mod is the list a self-hoster inherits, and
# it had drifted: three of the four direct dependencies were filed as indirect.
static:
	@CGO_ENABLED=0 go build -o /dev/null ./cmd/klyft \
	  || { echo "klyft does not build without cgo"; exit 1; }
	@go mod tidy -diff \
	  || { echo "go.mod is out of date; run: go mod tidy"; exit 1; }

clean:
	rm -f klyft
	go clean -testcache
