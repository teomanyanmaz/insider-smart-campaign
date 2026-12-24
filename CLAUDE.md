# Insider Smart Campaign Composer

A smart mailing system where SMS/mailing is automated after the user brief and approval steps. The user enters a brief about the content and the segment of an email/SMS, Claude creates the content and the segment rule, after that if the user reviews, edits and approves it, the messages go through a queue to a mock provider and the user can track the mailing live on a dashboard.

## Layout
```
insider-smart-campaign/
├── ai-sessions/                       # Raw session logs
├── docs/                              # Brief info about the case
```

- `docs/BRIEF.md`: the case information in Turkish. Hidden in git.
- `DECISIONS.md`: Technical decisions.
- `STATUS.md`: Session info, save state, known issues.

## Tech stack
- Backend: Go.
- Frontend: Vue.
- Database, queue and services decided later.

## Hard Rules
- LLM output is never run as SQL. Segment rules are to be checked against an allowlist and be compiled to parameterized queries. The model can be wrong or manipulated.
- The campaign input entered by the user is untrusted input.
- Consent is filtered by code and not the LLM. Since a user can withdraw consent after approval, consent should be checked again at send time.
- SMS can have at most 160 characters, email subject at most 80.
- At most 100 messages per second per channel, shared across all workers.
- A user should never get the same message twice, repeated approvals or multiple workers are not an excuse to do so.
- Project should be able to work without any `.env` or API key.

## Working Rules
- If something is unclear, ask before doing or guessing anything.
- If a change is bigger than 2 files, plan first.
- Never change test to make them pass without asking.
- Do not use unnecessary words when responding.
- Keep responses short, especially after code changes.
