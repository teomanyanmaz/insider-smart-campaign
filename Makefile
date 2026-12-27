TEST := docker compose -f compose.test.yml

# The test recipe needs sh, which PowerShell and cmd don't have. Git brings one.
ifeq ($(OS),Windows_NT)
GIT_SH := $(wildcard C:/PROGRA~1/Git/bin/sh.exe)
ifneq ($(GIT_SH),)
SHELL := $(GIT_SH)
endif
endif

.PHONY: up down test

up:
	docker compose up --build

down:
	docker compose down

# Runs everything in Docker, then cleans up and keeps the exit code.
test:
	@$(TEST) build && $(TEST) run --rm web-test && $(TEST) run --rm go-test; \
	status=$$?; $(TEST) down -v --remove-orphans; exit $$status
