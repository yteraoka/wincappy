VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/yteraoka/wincappy/internal/core.Version=$(VERSION)

.PHONY: test vet windows clean

test:
	go test ./...

vet:
	go vet ./...
	GOOS=windows go vet ./...

windows:
	GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/wincappy-amd64.exe ./cmd/wincappy
	GOOS=windows GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/wincappy-arm64.exe ./cmd/wincappy

clean:
	rm -rf dist
