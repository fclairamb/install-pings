.PHONY: build test lint run

build:
	CGO_ENABLED=0 go build -trimpath -o install-pings .

test:
	go test -race ./...

lint:
	golangci-lint run ./...

run:
	go run .
