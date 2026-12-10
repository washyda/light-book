.PHONY: build test check run

build:
	npm --prefix web ci
	npm --prefix web run build
	mkdir -p bin
	go build -buildvcs=false -tags embedweb -trimpath -o bin/lightbook .

test:
	go test -buildvcs=false -race ./...

check: test
	cd web && npm exec -- tsc -b
	npm --prefix web test

run:
	go run -buildvcs=false .
