VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X main.version=$(VERSION)

.PHONY: build test race fmt vet lint notices clean

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o onair .

test:
	go test ./...

race:
	go test -race ./...

fmt:
	gofmt -w .

vet:
	go vet ./...

# The same gofmt and vet checks CI runs; fails on any unformatted file.
lint: vet
	@unformatted="$$(gofmt -l .)"; \
	if [ -n "$$unformatted" ]; then \
		echo "gofmt needed on:"; echo "$$unformatted"; exit 1; \
	fi

# Regenerate THIRD_PARTY_NOTICES.md; run it whenever go.mod changes.
notices:
	./scripts/third-party-notices.sh

clean:
	rm -rf onair dist coverage.txt coverage.html
