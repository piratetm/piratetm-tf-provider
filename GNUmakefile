BINARY = terraform-provider-piratetm
GO     = GOWORK=off go

.PHONY: default build install fmt lint test docs clean

default: fmt lint test

build:
	$(GO) build -o $(BINARY) .

install:
	$(GO) install .

fmt:
	gofmt -w .
	terraform fmt -recursive examples

lint:
	@test -z "$$(gofmt -l .)" || (echo "gofmt needed:"; gofmt -l .; exit 1)
	$(GO) vet ./...

test:
	$(GO) test ./... -count=1 -timeout 15m

docs:
	$(GO) generate ./...

clean:
	$(GO) clean
	rm -f terraform-provider-piratetm
	rm -fr dist
