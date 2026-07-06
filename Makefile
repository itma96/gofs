# gofs — common dev tasks. Run from the repo root: `make <target>`.

BIN := gofs

.PHONY: build test race cover vet fmt check verify mount clean

## build  — compile the gofs binary
build:
	go build -o $(BIN) ./cmd/gofs

## test   — run all unit tests (cached; only changed packages re-run)
test:
	go test ./...

## race   — run all unit tests under the race detector
race:
	go test -race ./...

## cover  — run tests and print per-package coverage
cover:
	go test -cover ./...

## vet    — static analysis (catches real bugs go build misses)
vet:
	go vet ./...

## fmt    — format every Go file in place
fmt:
	gofmt -l -w .

## check  — the pre-commit gate: format, vet, then race-test everything
check: fmt vet race

## verify — build + mount + exercise the filesystem (smoke test)
verify: build
	bash scripts/verify.sh

## clean  — remove the built binary and test cache
clean:
	rm -f $(BIN); go clean -testcache
