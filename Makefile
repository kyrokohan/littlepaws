.PHONY: vet check

# CI sets RACE=-race; the relay's pumps run on goroutines.
RACE ?=

vet:
	@test -z "$$(gofmt -l .)" || (echo "gofmt needed:"; gofmt -l .; exit 1)
	go vet ./...

check: vet
	go test $(RACE) ./...
