VERSION ?= 0.5.26
GOFLAGS := -trimpath -ldflags "-s -w -X main.version=$(VERSION)"

.PHONY: all web build linux test clean

all: linux

web:
	cd web && npm ci && npm run build

build: web
	CGO_ENABLED=0 go build $(GOFLAGS) -o bin/teladeck ./cmd/teladeck

linux: web
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build $(GOFLAGS) -o dist/teladeck-linux-amd64 ./cmd/teladeck

test:
	go vet ./...
	go test -race ./...

clean:
	rm -rf bin dist
