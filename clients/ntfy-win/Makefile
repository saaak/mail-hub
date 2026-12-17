IMAGE_GO ?= golang:1.26-bookworm
VERSION ?= 0.1.0

.PHONY: build test vet clean

build:
	mkdir -p dist
	docker build \
		--build-arg VERSION=$(VERSION) \
		--target export \
		--output type=local,dest=dist \
		.

test:
	docker run --rm -v "$(CURDIR)":/src -w /src $(IMAGE_GO) \
		sh -c 'go test ./...'

vet:
	docker run --rm -v "$(CURDIR)":/src -w /src $(IMAGE_GO) \
		sh -c 'GOOS=windows GOARCH=386 go vet ./...'

clean:
	rm -rf dist
