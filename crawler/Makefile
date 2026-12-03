.PHONY: help run test db migrate lint

.DEFAULT_GOAL := help

help:
	@echo "make db       start PostgreSQL with docker compose"
	@echo "make migrate  apply database migrations (ARGS selects the goose command)"
	@echo "make run      start the crawler (reads .env)"
	@echo "make test     run all tests with the race detector"
	@echo "make lint     run golangci-lint"

db:
	docker compose up -d

migrate:
	go run ./cmd/migrate $(or $(ARGS),up)

run:
	go run ./cmd/crawler

test:
	go test -race ./...

lint:
	golangci-lint run ./...
	golangci-lint fmt --diff
