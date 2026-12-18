SHELL := /bin/bash
GO_IMAGE ?= golang:1.25
GOPROXY ?= https://goproxy.cn,https://proxy.golang.org,direct
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
APPNAME ?= mail-hub
FPK_VERSION ?= 1.2.2
SIGN ?= 0
BUILD_TIME ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w -X mailhub/internal/version.Version=$(VERSION) -X mailhub/internal/version.BuildTime=$(BUILD_TIME)

# All Go work happens inside golang:1.25 — the NAS host has no Go toolchain.
GO = docker run --rm \
	-v "$(CURDIR)":/src \
	-v "$(CURDIR)/.cache/go-mod":/go/pkg/mod \
	-v "$(CURDIR)/.cache/go-build":/root/.cache/go-build \
	-w /src \
	-e CGO_ENABLED=0 \
	-e GOFLAGS=-mod=mod \
	-e GOPROXY=$(GOPROXY) \
	$(GO_IMAGE) go

.PHONY: cache mod tidy build cross test vet fmt verify race clean docker-build fpk

cache:
	@mkdir -p .cache/go-mod .cache/go-build dist

mod tidy: cache
	$(GO) mod tidy

build: cache
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o dist/mailhub ./cmd/mailhub
	@ls -lh dist/mailhub

# Static binaries for NAS (amd64) and ARM boxes (arm64), no host Go needed.
cross: cache
	@for arch in amd64 arm64; do \
		echo "building linux/$$arch"; \
		docker run --rm \
			-v "$(CURDIR)":/src \
			-v "$(CURDIR)/.cache/go-mod":/go/pkg/mod \
			-v "$(CURDIR)/.cache/go-build":/root/.cache/go-build \
			-w /src \
			-e CGO_ENABLED=0 \
			-e GOOS=linux \
			-e GOARCH=$$arch \
			-e GOFLAGS=-mod=mod \
			-e GOPROXY=$(GOPROXY) \
			$(GO_IMAGE) go build -trimpath -ldflags "$(LDFLAGS)" -o dist/mailhub-linux-$$arch ./cmd/mailhub || exit 1; \
	done
	@ls -lh dist/mailhub-linux-*

test: cache
	$(GO) test ./...

vet: cache
	$(GO) vet ./...

verify: vet test

race: cache
	docker run --rm \
		-v "$(CURDIR)":/src \
		-v "$(CURDIR)/.cache/go-mod":/go/pkg/mod \
		-v "$(CURDIR)/.cache/go-build":/root/.cache/go-build \
		-w /src \
		-e CGO_ENABLED=1 \
		-e GOFLAGS=-mod=mod \
		-e GOPROXY=$(GOPROXY) \
		$(GO_IMAGE) go test -race ./...

fmt: cache
	$(GO) fmt ./...

clean:
	rm -rf dist .cache/go-build

docker-build:
	docker build --build-arg VERSION=$(VERSION) --build-arg BUILD_TIME=$(BUILD_TIME) \
		-t mail-hub:latest -t mail-hub:$(VERSION) .

# 打飞牛 fnOS 的 fPK（x86 / arm），依赖本机 fnpack。
fpk: cross
	APPNAME=$(APPNAME) VERSION=$(FPK_VERSION) SIGN=$(SIGN) ./packaging/fnos/build.sh
