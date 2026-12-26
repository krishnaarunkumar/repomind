.PHONY: build web typecheck test vet run index dev

build: web
	go build -o bin/repomind ./cmd/repomind

web:
	npm --prefix web run build

typecheck:
	npm --prefix web run typecheck

test:
	go test ./...

vet:
	go vet ./...

run:
	go run ./cmd/repomind serve --with-worker

index:
	go run ./cmd/repomind index --repo .

dev:
	npm run dev
