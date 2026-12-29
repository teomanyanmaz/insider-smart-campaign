# Status

Last updated: 2026-12-29. Deadline: 2026-12-31.

## Current state
Step 8 is done. Failed messages are retried, a 429 pauses its channel, and the dashboard shows failures, retries, pauses, totals and a consent list. `/metrics` has the same numbers. All tests pass.

Next: `/risk-audit`, then step 5, Claude and evals.

## Done
- Case brief read, open questions answered.
- CLAUDE.md rules written.
- Tech stack reasons added to DECISIONS.md. Architecture planned.
- Step 1: Skeleton.
- Step 2: Audience, no AI yet (groundwork, migrations and seed, segment rules, rule editor).
- Step 3: Brief to segment (mock AI).
- Step 4: Content (mock AI).
- Step 6: Approval.
- Step 7: Sending and basic dashboard.
- Step 8: Reliability.

## Next
In this order. Step 5 was moved and keeps its number.

- Step 5: Claude and evals
- Editing the audience (change the rule, or build it by hand)
- Step 9: Finish

## Open decisions
- Whether to test with the real Claude API.
- Whether to add login or other bonuses, after the core works.

## Known issues
- README.md has setup steps. It still needs an architecture summary and limitations before delivery.
