.DEFAULT_GOAL := build
.PHONY: deps build test vet fmt clean
deps:
	go mod tidy
build:
	go build -trimpath -o netscout .
test:
	go test -race ./...
vet:
	go vet ./...
fmt:
	gofmt -w *.go
clean:
	rm -f netscout netscout.exe
