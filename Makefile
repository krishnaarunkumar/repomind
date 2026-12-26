.PHONY: analyzers build web typecheck test vet run index dev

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

# The programs that read other languages, for running and testing outside
# Docker. They are built in containers, so no compiler is needed here.
analyzers:
	npm --prefix analyzers/javascript ci --ignore-scripts --no-audit --no-fund
	docker build --target java -t repomind-java-tools .
	rm -rf analyzers/java/lib analyzers/java/runtime
	id=$$(docker create repomind-java-tools) && docker cp -q $$id:/out/java/. analyzers/java/ && docker rm $$id
