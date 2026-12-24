.PHONY: run order kitchen build test race lint cover e2e docs check

# Statement coverage floor for each package under internal/.
COVER_FLOOR := 80

# The order service, on localhost:8080, with its data in slices.db.
run:
	go run ./cmd/orderservice

# The order builder, in a second terminal.
order:
	go run ./cmd/slices

# The restaurant's side: make kitchen ARGS="list", or ARGS="start <order id>".
kitchen:
	go run ./cmd/slices kitchen $(ARGS)

build:
	@mkdir -p build
	go build -o build/orderservice ./cmd/orderservice
	go build -o build/slices ./cmd/slices

test:
	go test ./...

race:
	go test -race ./...

lint:
	@test -z "$$(gofmt -l .)" || (gofmt -l . && echo "run gofmt -w ." && exit 1)
	go vet ./...
	go run ./cmd/docgen -check

cover:
	@bash bin/cover.sh $(COVER_FLOOR)

# Builds both programs and runs them as two real processes talking over the network.
e2e: build
	@bash bin/e2e.sh

# Writes docs/openapi.json and the generated parts of the README and docs/DESIGN.md from the code.
docs:
	go run ./cmd/docgen

check: lint race cover e2e
