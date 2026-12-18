IMAGE_GO ?= golang:1.26-bookworm
VERSION ?= 0.3.0
GOPROXY ?= https://proxy.golang.org,direct

.PHONY: build test vet clean

build:
	mkdir -p dist
	docker build \
		--build-arg GOPROXY=$(GOPROXY) \
		--build-arg VERSION=$(VERSION) \
		--target export \
		--output type=local,dest=dist \
		.

test:
	docker run --rm -e GOPROXY=$(GOPROXY) -v "$(CURDIR)":/src -w /src $(IMAGE_GO) \
		sh -c 'go test ./...'

vet:
	docker run --rm -e GOPROXY=$(GOPROXY) -v "$(CURDIR)":/src -w /src $(IMAGE_GO) \
		sh -c 'GOOS=windows GOARCH=386 go vet ./...'

clean:
	rm -rf dist
