.PHONY: help run test lint

.DEFAULT_GOAL := help

help:
	@echo "make run   serve GET /search and GET /semantic (reads .env)"
	@echo "make test  run all tests with the race detector"
	@echo "make lint  run golangci-lint"

run:
	go run ./cmd/searchapi

test:
	go test -race ./...

lint:
	golangci-lint run ./...
	golangci-lint fmt --diff
