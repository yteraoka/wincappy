VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/yteraoka/wincappy/internal/core.Version=$(VERSION)

.PHONY: test vet windows clean

test:
	go test ./...

vet:
	go vet ./...
	GOOS=windows go vet ./...

# cappy.exe is the CLI; wincappy.exe is the tray app (a GUI program: no console window)
windows:
	for arch in amd64 arm64; do \
		GOOS=windows GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" -o dist/windows-$$arch/cappy.exe ./cmd/cappy && \
		GOOS=windows GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS) -H windowsgui" -o dist/windows-$$arch/wincappy.exe ./cmd/wincappy || exit 1; \
	done

clean:
	rm -rf dist
