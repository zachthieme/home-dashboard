.PHONY: build run test lint image

build:
	go build -o home-dashboard .

run:
	DATA_DIR=data go run .

test:
	go test -race -count=1 ./...

lint:
	golangci-lint run

image:
	docker build -t home-dashboard:dev .
