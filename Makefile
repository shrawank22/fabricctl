# The Go module path is defined here and only here. Rename with:
#   make rename-module MODULE=github.com/acme/fabricctl
MODULE ?= github.com/your-org/fabricctl
CURRENT_MODULE := $(shell go list -m 2>/dev/null)

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X $(CURRENT_MODULE)/internal/versions.BuildVersion=$(VERSION)
GOFLAGS_STATIC := CGO_ENABLED=0

.PHONY: all build build-all test test-integration lint fmt tidy clean rename-module explorer-image

all: lint test build

build:
	$(GOFLAGS_STATIC) go build -trimpath -ldflags '$(LDFLAGS)' -o bin/fabricctl ./cmd/fabricctl

build-all:
	$(GOFLAGS_STATIC) GOOS=linux  GOARCH=amd64 go build -trimpath -ldflags '$(LDFLAGS)' -o dist/fabricctl-linux-amd64  ./cmd/fabricctl
	$(GOFLAGS_STATIC) GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags '$(LDFLAGS)' -o dist/fabricctl-darwin-arm64 ./cmd/fabricctl

# The explorer image is built locally and deployed by `fabricctl up` when explorer.enabled.
explorer-image:
	docker build -f explorer/Dockerfile -t fabricctl/explorer:$(VERSION) .

test:
	go test -race -count=1 ./...

test-integration: build
	go test -tags integration -count=1 -timeout 60m ./tests/...

lint:
	golangci-lint run ./...

fmt:
	gofmt -s -w .

tidy:
	go mod tidy

clean:
	rm -rf bin dist coverage.out

rename-module:
	@test -n "$(CURRENT_MODULE)" || (echo "cannot determine current module" && exit 1)
	@test "$(MODULE)" != "$(CURRENT_MODULE)" || (echo "module already $(MODULE)" && exit 0)
	go mod edit -module $(MODULE)
	grep -rl --include='*.go' '"$(CURRENT_MODULE)/' . | xargs -r sed -i.bak 's#"$(CURRENT_MODULE)/#"$(MODULE)/#g'
	find . -name '*.go.bak' -delete
	sed -i.bak 's#^MODULE ?= .*#MODULE ?= $(MODULE)#' Makefile && rm -f Makefile.bak
	go build ./... && echo "module renamed to $(MODULE)"
