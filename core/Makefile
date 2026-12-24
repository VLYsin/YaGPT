.PHONY: test build up down logs status
test:
	go test -race ./...
	go vet ./...
build:
	docker compose build
up:
	docker compose up -d
down:
	docker compose stop
logs:
	docker compose logs -f
status:
	docker compose ps
