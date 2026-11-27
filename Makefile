VERSION ?= 0.1.0-dev
BIN_DIR := bin
BIN := $(BIN_DIR)/mediafetch
DIST_DIR := dist
PREFIX ?= $(HOME)/.local
LDFLAGS := -X github.com/dag12y/mediafetch/internal/app.Version=$(VERSION)

.PHONY: build run test fmt vet check clean install uninstall release-linux

build:
	mkdir -p $(BIN_DIR)
	go build -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/mediafetch

run:
	go run ./cmd/mediafetch

test:
	go test ./...

fmt:
	go fmt ./...

vet:
	go vet ./...

check: test vet

clean:
	rm -rf $(BIN_DIR)

install: build
	install -D -m 755 $(BIN) "$(DESTDIR)$(PREFIX)/bin/mediafetch"

uninstall:
	rm -f "$(DESTDIR)$(PREFIX)/bin/mediafetch"

release-linux:
	mkdir -p $(DIST_DIR)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o "$(DIST_DIR)/mediafetch-$(VERSION)-linux-amd64" ./cmd/mediafetch
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o "$(DIST_DIR)/mediafetch-$(VERSION)-linux-arm64" ./cmd/mediafetch
	cd $(DIST_DIR) && sha256sum "mediafetch-$(VERSION)-linux-amd64" "mediafetch-$(VERSION)-linux-arm64" > "mediafetch-$(VERSION)-SHA256SUMS"
