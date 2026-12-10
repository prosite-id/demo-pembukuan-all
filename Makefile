.PHONY: ci vet test build

ci: vet test build

vet:
	go vet ./...

test:
	go test ./...

build:
	CGO_ENABLED=0 go build -o /tmp/pembukuan-ci-bin .
