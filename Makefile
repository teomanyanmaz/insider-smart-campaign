TEST := docker compose -f compose.test.yml

.PHONY: up down test

up:
	docker compose up --build

down:
	docker compose down

# Runs everything in Docker, then cleans up and keeps the exit code.
test:
	@$(TEST) build && $(TEST) run --rm web-test && $(TEST) run --rm go-test; \
	status=$$?; $(TEST) down -v --remove-orphans; exit $$status
