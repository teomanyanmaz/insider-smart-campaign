# Edge campaign

A smart mailing system where SMS/mailing is automated after the user brief and approval steps. The user enters a brief about the content and the segment of an email/SMS, Claude creates the content and the segment rule, after that if the user reviews, edits and approves it, the messages go through a queue to a mock provider and the user can track the mailing live on a dashboard.

## Layout
```
insider-campaign/
├── .claude/         # Subagents, hooks, coding rules and the /risk-audit command
├── ai-sessions/     # Exported session logs
├── browser-test/    # Browser test of the whole flow
├── cmd/             # Go programs
├── docs/AUDIT.md    # Risk audit findings and fixes
├── docs/BRIEF.md    # Case brief in Turkish, gitignored
├── docs/PLAN.md     # Approved design and build order
├── evals/           # Briefs with expected results, and the eval report
├── internal/        # Go packages
├── migrations/      # Database migrations
├── web/             # Vue app
├── CLAUDE.md
├── DECISIONS.md     # Technical decisions, alternatives, reasons
├── README.md        # Setup, architecture summary, limitations
└── STATUS.md        # Progress, next steps, known issues
```

## Commands
- `docker compose up --build`: run the app at http://127.0.0.1:8080
- `make test`: run all tests in Docker
- `make test-browser`: click through the whole app in a real browser
- `make eval`: test the AI on all briefs, costs money with an API key (`RUNS=3` repeats each)

## Tech stack
- Backend: Go.
- Frontend: Vue.
- Database and queue: PostgreSQL.

## Hard Rules
- LLM output is always untrusted. It must be structured JSON, is validated in the backend before use and again at approval, and is never run as SQL or rendered with `v-html`. Segment rules are checked against an allowlist and compiled to parameterized queries.
- The campaign input entered by the user is untrusted input.
- Unsupported brief criteria are shown to the user and block approval, never silently dropped.
- Nothing is sent without human approval. The audience is fixed at approval.
- Consent is filtered by code and not the LLM. Since a user can withdraw consent after approval, consent should be checked again at send time.
- SMS can have at most 160 characters, email subject at most 80. Check in code after variables like `{{first_name}}` are filled in, per recipient.
- At most 100 messages per second per channel, shared across all workers. Retries count toward the limit.
- A user should never get the same message twice, even with repeated approvals, multiple workers or a connection lost after the provider accepted. Retries reuse the same idempotency key.
- Retries respect `Retry-After`, in both seconds and HTTP date formats.
- Project should be able to work without any `.env` or API key.
- `make test` needs only Docker: no API key or local Go/Node.
- Segment date windows are locked to when the brief was submitted, but purchases are checked until approval.
- Broad audiences, including all users, need extra confirmation, enforced by the backend.
- If the brief names no channel, default to email.

## Working Rules
- If something is unclear, ask before doing or guessing anything.
- If a change is bigger than 2 files, plan first.
- Before starting a build step, read docs/PLAN.md for the design and STATUS.md for progress. If the plan needs to change, ask first, then update docs/PLAN.md.
- Core flow first. No bonus features (login, scheduling, A/B, per-user language, CI) until the core works end to end.
- Change Go and Vue files with the Read, Edit and Write tools, not shell commands, so the rules in `.claude/rules/` load.
- After a Go or Vue change is complete and its tests pass, run the `code-reviewer` subagent on the diff before presenting the change to the user. Run it once per finished change, not after each small edit, and skip it for changes that only touch docs. Check each finding, fix the real ones, rerun the tests, then tell the user what was found, fixed or rejected and why. When starting it, say which build step we are on and what isn't built yet.
- `/risk-audit` is started only by the user. Remind them to run it after the approval, sending and reliability steps, and before delivery.
- Never change test to make them pass without asking.
- UI, code and docs are in English. Generated content follows the brief's language.
- Record important decisions in DECISIONS.md with alternatives and reasons, in short explanations. No approval needed first, but always tell the user what was added or changed so they can check it matches what was meant.
- Never edit CLAUDE.md, README.md or STATUS.md without approval. When a change makes them outdated, propose the exact update and apply it only once approved.
- Remove API keys and personal information from session exports before committing.
- Do not use unnecessary words when responding.
- Keep responses short, especially after code changes.
