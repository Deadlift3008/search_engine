.PHONY: help run fetch parse test db kafka migrate lint

.DEFAULT_GOAL := help

help:
	@echo "make db       start PostgreSQL"
	@echo "make kafka    start Kafka"
	@echo "make migrate  apply database migrations (ARGS selects the goose command)"
	@echo "make run      fetch and parse in one process (reads .env)"
	@echo "make fetch    only download URLs from crawl.urls"
	@echo "make parse    only parse URLs from crawl.pages"
	@echo "make test     run all tests with the race detector"
	@echo "make lint     run golangci-lint"

db:
	docker compose up -d postgres

kafka:
	docker compose up -d kafka

migrate:
	go run ./cmd/migrate $(or $(ARGS),up)

run:
	CRAWL_ROLE=both go run ./cmd/crawler

fetch:
	CRAWL_ROLE=fetch go run ./cmd/crawler

parse:
	CRAWL_ROLE=parse go run ./cmd/crawler

test:
	go test -race ./...

lint:
	golangci-lint run ./...
	golangci-lint fmt --diff
