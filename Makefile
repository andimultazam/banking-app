.PHONY: test fmt vet tidy check

test:
	go test ./...

fmt:
	gofmt -l -w .

vet:
	go vet ./...

tidy:
	go mod tidy

check: vet test
