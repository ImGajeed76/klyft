.PHONY: check check-fast fmt lint test build clean

# The gate. Run this before every commit.
check: fmt lint test

# While iterating. Skips the slower whole-repo lint pass.
check-fast: fmt
	go vet ./...
	go test ./...

fmt:
	go tool golangci-lint fmt ./...

lint:
	go tool golangci-lint run ./...

test:
	go test ./...

build:
	go build -o klyft ./cmd/klyft

clean:
	rm -f klyft
	go clean -testcache
