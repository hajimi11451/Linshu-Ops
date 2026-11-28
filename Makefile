.PHONY: all build-front build build-linux-arm64 build-linux-amd64 test dev clean

APP_NAME := linshu-ops
VERSION  := $(shell git describe --tags --always --dirty 2>/dev/null || echo v2.0.0)
LDFLAGS  := -s -w -X main.version=$(VERSION)

all: build-front build

build-front:
	cd front && npm ci --no-audit --no-fund && npm run build

build: build-front
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(APP_NAME) ./cmd/linshu-ops

build-linux-arm64: build-front
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(APP_NAME)-linux-arm64 ./cmd/linshu-ops

build-linux-amd64: build-front
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(APP_NAME)-linux-amd64 ./cmd/linshu-ops

test:
	go test -v -race ./...

dev:
	go run ./cmd/linshu-ops

clean:
	rm -rf bin web/dist/* front/dist
	touch web/dist/.gitkeep
