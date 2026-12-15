VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse HEAD 2>/dev/null)
LDFLAGS := -s -w \
  -X github.com/siddarthkay/slopcop/internal/version.Version=$(VERSION) \
  -X github.com/siddarthkay/slopcop/internal/version.Commit=$(COMMIT)

.PHONY: build test lint self fmt image clean

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o slopcop ./cmd/slopcop

test:
	go test -race ./...

# Every rule against its own examples, plus the prefilter consistency check.
lint: build
	./slopcop doctor

# The tool held to the standard it enforces.
self: build
	./slopcop .

fmt:
	gofmt -w .

image:
	docker build --target full -t slopcop:full --build-arg VERSION=$(VERSION) .

clean:
	rm -rf slopcop dist .slopcop-cache
