VERSION ?= 0.1.0-dev
BIN_DIR := bin
BIN := $(BIN_DIR)/mediafetch
LDFLAGS := -X github.com/dag12y/mediafetch/internal/app.Version=$(VERSION)

.PHONY: build run test fmt vet clean install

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

clean:
	rm -rf $(BIN_DIR)

install:
	go install -ldflags "$(LDFLAGS)" ./cmd/mediafetch
