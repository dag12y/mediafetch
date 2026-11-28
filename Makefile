VERSION ?= 0.1.1-dev
BIN_DIR := bin
BIN := $(BIN_DIR)/mediafetch
LAUNCHER := $(BIN_DIR)/mediafetch-omarchy
DIST_DIR := dist
PREFIX ?= $(HOME)/.local
LDFLAGS := -X github.com/dag12y/mediafetch/internal/app.Version=$(VERSION)

.PHONY: build run test fmt fmt-check vet check clean install uninstall release-linux

build:
	mkdir -p $(BIN_DIR)
	go build -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/mediafetch
	go build -o $(LAUNCHER) ./cmd/mediafetch-omarchy

run:
	go run ./cmd/mediafetch

test:
	go test ./...

fmt:
	go fmt ./...

fmt-check:
	@files=$$(find . -type f -name '*.go' -not -path './.git/*' -print0 | xargs -0 gofmt -l); \
	if [ -n "$$files" ]; then printf '%s\n' "$$files"; exit 1; fi

vet:
	go vet ./...

check: fmt-check
	go vet ./...
	go test ./...
	go test -race ./...
	go build ./...
	$(MAKE) build

clean:
	rm -rf $(BIN_DIR) $(DIST_DIR)

install: build
	install -D -m 755 $(BIN) "$(DESTDIR)$(PREFIX)/bin/mediafetch"
	install -D -m 755 $(LAUNCHER) "$(DESTDIR)$(PREFIX)/bin/mediafetch-omarchy"
	install -D -m 644 integrations/omarchy/mediafetch.desktop "$(DESTDIR)$(PREFIX)/share/applications/mediafetch.desktop"

uninstall:
	rm -f "$(DESTDIR)$(PREFIX)/bin/mediafetch"
	rm -f "$(DESTDIR)$(PREFIX)/bin/mediafetch-omarchy"
	rm -f "$(DESTDIR)$(PREFIX)/share/applications/mediafetch.desktop"

release-linux:
	mkdir -p $(DIST_DIR)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o "$(DIST_DIR)/mediafetch-$(VERSION)-linux-amd64" ./cmd/mediafetch
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o "$(DIST_DIR)/mediafetch-$(VERSION)-linux-arm64" ./cmd/mediafetch
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "$(DIST_DIR)/mediafetch-omarchy-$(VERSION)-linux-amd64" ./cmd/mediafetch-omarchy
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o "$(DIST_DIR)/mediafetch-omarchy-$(VERSION)-linux-arm64" ./cmd/mediafetch-omarchy
	cd $(DIST_DIR) && \
		tar -czf "mediafetch-$(VERSION)-linux-amd64.tar.gz" "mediafetch-$(VERSION)-linux-amd64" "mediafetch-omarchy-$(VERSION)-linux-amd64" && \
		tar -czf "mediafetch-$(VERSION)-linux-arm64.tar.gz" "mediafetch-$(VERSION)-linux-arm64" "mediafetch-omarchy-$(VERSION)-linux-arm64" && \
		sha256sum "mediafetch-$(VERSION)-linux-amd64.tar.gz" "mediafetch-$(VERSION)-linux-arm64.tar.gz" > "mediafetch-$(VERSION)-SHA256SUMS"
