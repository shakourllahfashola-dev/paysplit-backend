.PHONY: run build test test-race vet db-up db-down

run:
	go run ./cmd/api

build:
	mkdir -p bin && go build -o bin/paysplit-api ./cmd/api

test:
	go test -v ./...

test-race:
	go test -race -v ./...

vet:
	go vet ./...

db-up:
	docker compose up -d

db-down:
	docker compose down
