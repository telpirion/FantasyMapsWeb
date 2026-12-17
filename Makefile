.PHONY: build test vet run clean

build:
	go build -o bin/FantasyMapsWeb .

vet:
	go vet ./...

test:
	go test -count=1 -race ./...

run:
	go run .

clean:
	rm -rf bin/
