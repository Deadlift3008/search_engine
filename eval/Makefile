.PHONY: help run test lint

.DEFAULT_GOAL := help

help:
	@echo "make run   score the fixture with current SEARCH_* settings"
	@echo "make test  run unit tests"
	@echo "make lint  run golangci-lint"

run:
	go run ./cmd/eval

test:
	go test -race ./...

lint:
	golangci-lint run ./...
	golangci-lint fmt --diff
