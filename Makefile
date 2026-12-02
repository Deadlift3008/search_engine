.PHONY: help run test db

.DEFAULT_GOAL := help

help:
	@echo "make db     start PostgreSQL with docker compose"
	@echo "make run    start the crawler (reads .env, flags override it)"
	@echo "make test   run all tests with the race detector"
	@echo "make run ARGS='-depth 0 -pages 1'"

db:
	docker compose up -d

run:
	go run ./cmd/crawler $(ARGS)

test:
	go test -race ./...
