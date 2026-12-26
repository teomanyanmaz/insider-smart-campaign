---
paths:
  - "**/*.go"
---

# Go rules

`gofmt`, `go vet` and `staticcheck` check most style. These are the rules they can't check.

- **Packages:** `cmd/` only reads settings and wires things together. Logic goes in `internal/`, in the packages listed in `docs/PLAN.md`.
- **SQL:** only in `internal/store`, plus the rule compiler in `internal/segment`. Values are always parameters, never part of the string.
- **Handlers:** they decode, call one function and write the response. Rules and decisions live outside `httpapi`.
- **Interfaces:** define them where they are used, and only when there is a second implementation or a test needs one.
- **Context:** pass `ctx` first to anything that does I/O. Set a timeout on every network call.
- **Transactions:** keep them short. Never call the LLM or the provider while one is open.
- **Errors:** wrap with what was being done, such as `fmt.Errorf("claim messages: %w", err)`. Log an error once, where it is handled. Never send internal details to the client.
- **Goroutines:** each one has an owner that can stop it and wait for it.
- **Time:** use the database clock for leases, send slots and pauses, because workers can disagree. Pass time in as a value where tests need to control it.
- **JSON:** use `snake_case` names. Return `[]` instead of `null` for empty lists.
- **Comments:** explain why, not what.
- **Tests:** use table tests for rules and limits. Test SQL against the real test database, not a mock.
