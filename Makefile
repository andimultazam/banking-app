.PHONY: test race fmt vet tidy check run wire wire-check

test:
	go test ./...

race:
	go test -race ./...

fmt:
	gofmt -l -w .

vet:
	go vet ./...

tidy:
	go mod tidy

run:
	go run ./cmd

# Regenerate cmd/wire_gen.go after changing the dependency graph in cmd/wire.go.
wire:
	go tool wire ./cmd

# Fail if wire_gen.go is out of date with wire.go.
wire-check:
	go tool wire diff ./cmd

check: vet wire-check race
