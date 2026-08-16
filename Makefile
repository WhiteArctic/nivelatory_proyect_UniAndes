.PHONY: up down logs test integration-test build demo-reset

up:
	docker compose up --build

down:
	docker compose down --remove-orphans

logs:
	docker compose logs -f api worker frontend

test:
	docker compose --profile test run --rm go-test

integration-test:
	docker compose --profile integration-test run --rm go-integration-test

build:
	docker compose build

demo-reset:
	docker compose down -v --remove-orphans
	docker compose up --build -d
