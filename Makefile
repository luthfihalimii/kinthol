.PHONY: build test lint bench load release
build:
	go build -o ethold ./cmd/ethold

test:
	go test -race -cover ./...
	go test -race -cover -tags dev ./...

lint:
	go vet ./...
	go vet -tags dev ./...
	golangci-lint run ./...
	golangci-lint run --build-tags dev ./...

bench:
	go test -run='^$$' -bench=. -benchmem ./internal/ethol

load:
	k6 run scripts/health.js

release:
	goreleaser release --snapshot --skip=publish,before,sign
