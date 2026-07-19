.PHONY: build run test lint clean docker-build docker-up docker-down

BINARY := bin/upwork-tracker
CONFIG ?= config.yaml

build:
	go build -ldflags="-s -w" -o $(BINARY) ./cmd/upwork-tracker

run:
	CONFIG_PATH=$(CONFIG) go run ./cmd/upwork-tracker

test:
	go test ./...

lint:
	golangci-lint run

clean:
	rm -rf bin/

docker-build:
	docker build -t upwork-tracker .

docker-up:
	docker-compose up -d

docker-down:
	docker-compose down

dev:
	air
