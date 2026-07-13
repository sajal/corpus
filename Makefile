VERSION ?= $(shell git describe --always --dirty 2>/dev/null || echo dev)

# Deploy target host (ssh). Override: make deploy HOST=myserver
HOST ?=

.PHONY: build test vet deploy clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o build/corpus ./cmd/corpus

vet:
	go vet ./...

test: vet
	go test ./...

# Build, copy the binary over, atomically swap it in, restart the service.
deploy: build
ifeq ($(HOST),)
	$(error set HOST, e.g. make deploy HOST=myserver)
endif
	rsync -z build/corpus $(HOST):/tmp/corpus.new
	ssh $(HOST) 'sudo install -m 0755 /tmp/corpus.new /usr/local/bin/corpus && rm /tmp/corpus.new && sudo systemctl restart corpus'

clean:
	rm -rf build
