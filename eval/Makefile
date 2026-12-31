.PHONY: help run sweep test lint

.DEFAULT_GOAL := help

help:
	@echo "make run    score the fixture with current SEARCH_* settings"
	@echo "make sweep  score every config in testdata/configs.json"
	@echo "make test   run unit tests"
	@echo "make lint   run golangci-lint"

run:
	go run ./cmd/eval

sweep:
	go run ./cmd/sweep

test:
	go test -race ./...

lint:
	golangci-lint run ./...
	golangci-lint fmt --diff
