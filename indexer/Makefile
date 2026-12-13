.PHONY: help es migrate run test lint

.DEFAULT_GOAL := help

help:
	@echo "make es       start Elasticsearch"
	@echo "make migrate  apply indexer migrations (ARGS selects the goose command)"
	@echo "make run      index pages until interrupted (reads .env)"
	@echo "make test     run all tests with the race detector"
	@echo "make lint     run golangci-lint"

es:
	docker compose up -d elasticsearch

migrate:
	go run ./cmd/migrate $(or $(ARGS),up)

run:
	go run ./cmd/indexer

test:
	go test -race ./...

lint:
	golangci-lint run ./...
	golangci-lint fmt --diff
