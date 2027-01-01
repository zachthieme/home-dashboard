.PHONY: build run test lint vuln image release

build:
	go build -o home-dashboard .

run:
	DATA_DIR=data go run .

test:
	go test -race -count=1 ./...

lint:
	go vet ./...
	golangci-lint run

# Fails if the code can reach a known vulnerability, or if the scan can't run.
# govulncheck is pinned here and run with "go run", so it needs no install and
# stays out of go.mod.
GOVULNCHECK = golang.org/x/vuln/cmd/govulncheck@v1.11.0

vuln:
	go run $(GOVULNCHECK) ./...

image:
	docker build -t home-dashboard:dev .

# Test what is committed, then push it. GitHub builds and publishes the image.
release:
	@test "$$(git branch --show-current)" = main || { echo "switch to main first"; exit 1; }
	@test -z "$$(git status --porcelain)" || { echo "commit or stash your changes first"; exit 1; }
	$(MAKE) test lint vuln
	git push origin main
