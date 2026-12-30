TEST := docker compose -f compose.test.yml
BROWSER := docker compose -f compose.yml -f compose.browser.yml
EVAL := docker compose -f compose.eval.yml
RUNS ?= 1

# The recipes need sh, which PowerShell and cmd don't have. Git brings one.
ifeq ($(OS),Windows_NT)
GIT_SH := $(wildcard C:/PROGRA~1/Git/bin/sh.exe)
ifneq ($(GIT_SH),)
SHELL := $(GIT_SH)
endif
endif

.PHONY: up down test test-browser eval

up:
	docker compose up --build

down:
	docker compose down

# Runs everything in Docker, then cleans up and keeps the exit code.
test:
	@$(TEST) build && $(TEST) run --rm web-test && $(TEST) run --rm go-test; \
	status=$$?; $(TEST) down -v --remove-orphans; exit $$status

# Clicks through the whole app in a real browser. It takes a few minutes the first time.
test-browser:
	@$(BROWSER) build && $(BROWSER) run --rm browser-test; \
	status=$$?; $(BROWSER) down -v --remove-orphans; exit $$status

# Costs money when there is an API key. RUNS=3 tries every brief three times.
# A report of the mock AI never replaces one of Claude.
eval:
	@rm -f evals/report.new; \
	$(EVAL) build && $(EVAL) run --rm -T -e RUNS=$(RUNS) eval > evals/report.new; \
	status=$$?; $(EVAL) down -v --remove-orphans; \
	report=evals/report.md; \
	if head -n 1 evals/report.new 2>/dev/null | grep -q MOCK; then report=evals/report-mock.md; fi; \
	if [ -s evals/report.new ]; then mv evals/report.new $$report; sed -n '/^| /p;/^## Results/q' $$report; echo "Full report: $$report"; \
	else rm -f evals/report.new; fi; \
	exit $$status
