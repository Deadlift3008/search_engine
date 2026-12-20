.PHONY: help es run reindex switch test lint

.DEFAULT_GOAL := help

help:
	@echo "make es      start Elasticsearch"
	@echo "make run     index pages until interrupted (reads .env)"
	@echo "make reindex fill the current schema index from crawler export"
	@echo "make switch  move the alias to VERSION (reads .env)"
	@echo "make test    run all tests with the race detector"
	@echo "make lint    run golangci-lint"

es:
	docker compose up -d elasticsearch

run:
	go run ./cmd/indexer

reindex:
	go run ./cmd/indexer reindex

switch:
	go run ./cmd/indexer switch $(VERSION)

test:
	go test -race ./...

lint:
	golangci-lint run ./...
	golangci-lint fmt --diff
