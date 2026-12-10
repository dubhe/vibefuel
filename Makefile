GO ?= go
VERSION ?= 0.1.0
COMMIT := $(shell git rev-parse --short=8 HEAD 2>/dev/null || echo dev)
BUILD_TIME := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
PKG := github.com/dubhe/vibefuel/internal/version
LDFLAGS := -s -w -X $(PKG).SemVer=$(VERSION) -X $(PKG).Commit=$(COMMIT) -X $(PKG).BuildTime=$(BUILD_TIME)

.PHONY: all lint privacy-lint test build cross-darwin clean

all: privacy-lint test build

privacy-lint:
	@bash ./scripts/privacy-lint.sh

lint: privacy-lint
	$(GO) vet ./...

test:
	$(GO) test -race ./...

build:
	@mkdir -p bin
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o bin/vibefuel ./cmd/vibefuel
	@chmod 755 bin/vibefuel

cross-darwin:
	@mkdir -p bin
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o bin/vibefuel-darwin-arm64 ./cmd/vibefuel
	GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o bin/vibefuel-darwin-amd64 ./cmd/vibefuel
	@chmod 755 bin/vibefuel-darwin-arm64 bin/vibefuel-darwin-amd64

clean:
	rm -rf bin dist coverage.out
