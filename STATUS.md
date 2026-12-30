# Status

Last updated: 2026-12-30. Deadline: 2026-12-31.

## Current state
Step 5 is done. With an API key, Claude reads the brief and writes the texts. Without one, or when Claude can't be used, the mock AI does. In the last `make eval`, Claude passed all 51 safety checks and 38 of 42 others. The example brief, a wrong key and no key were checked in the browser. All tests pass.

Next: editing the audience.

## Done
- Case brief read, open questions answered.
- CLAUDE.md rules written.
- Tech stack reasons added to DECISIONS.md. Architecture planned.
- Step 1: Skeleton.
- Step 2: Audience, no AI yet (groundwork, migrations and seed, segment rules, rule editor).
- Step 3: Brief to segment (mock AI).
- Step 4: Content (mock AI).
- Step 5: Claude and evals. Done after step 8.
- Step 6: Approval.
- Step 7: Sending and basic dashboard.
- Step 8: Reliability.

## Next
In this order.

- Editing the audience (change the rule, or build it by hand)
- Step 9: Finish

## Open decisions
- Whether to add login or other bonuses, after the core works.

## Known issues
- README.md has setup steps. It still needs an architecture summary and limitations before delivery.
