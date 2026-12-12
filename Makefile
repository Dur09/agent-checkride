.PHONY: all fmt vet test build
all: fmt vet test build
fmt:
	@test -z "$$(gofmt -l .)" || (gofmt -l . && echo "run: gofmt -w ." && exit 1)
vet:
	go vet ./...
test:
	go test -race -count=1 ./...
build:
	go build -trimpath -ldflags="-s -w" -o bin/agent-checkride ./cmd/agent-checkride
