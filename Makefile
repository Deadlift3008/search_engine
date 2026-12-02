.PHONY: help run test

.DEFAULT_GOAL := help

help:
	@echo "make run    start the crawler (reads .env, flags override it)"
	@echo "make test   run all tests with the race detector"
	@echo "make run ARGS='-depth 0 -pages 1'"

run:
	go run ./cmd/crawler $(ARGS)

test:
	go test -race ./...
