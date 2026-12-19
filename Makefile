TEST_DATABASE_URL ?= postgres://postgres@localhost:5432/ledger_test

.PHONY: run test lint

run:
	go run ./cmd/server

# -p 1: the test packages share one test database.
test:
	TEST_DATABASE_URL=$(TEST_DATABASE_URL) go test -race -p 1 ./...

lint:
	gofmt -l . | (! grep .)
	go vet ./...
