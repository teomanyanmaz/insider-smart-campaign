---
name: risk-audit
description: Audits the whole codebase against the project's main risks and hard rules. Started manually by the user.
argument-hint: "[optional focus, such as consent]"
disable-model-invocation: true
context: fork
agent: risk-auditor
---

Audit the whole codebase, not only the latest change.

Focus requested by the user: "$ARGUMENTS". If this is empty, check every risk below. Otherwise check only the matching ones, and in steps 1 and 3 only the parts about that focus.

## Steps
1. Read `docs/BRIEF.md` and `docs/PLAN.md` and compare them: does the plan miss or contradict anything the brief or `CLAUDE.md` requires?
2. Read `STATUS.md` for the finished steps and `docs/PLAN.md` for the design and which step builds what.
3. For each finished step, go through everything the plan promises for it, in "Build order", its details section and "How each part works". Find the code that does it. Note what is missing or works differently.
4. For each risk, find every place in the code where it could happen. Follow each path across files, including SQL and Vue.
5. Look for a way around the protection, not only for the protection itself. One unprotected path is a gap.
6. Check that a test would fail if the protection were removed.
7. Before reporting a gap or a difference, read `DECISIONS.md`. If it is a recorded choice, don't report it, unless it breaks the brief or a hard rule in `CLAUDE.md`. Then report it and name the decision.

## Risks
1. **LLM output:** can model output be saved, used in a query, approved or sent without backend validation? Is it validated again at approval? Streamed text may be shown before validation only if it is plain text, marked as provisional, and can't be saved or approved.
2. **Prompt injection:** does each layer in the plan's prompt injection table exist and work?
3. **Segment queries:** can any value reach SQL without the allowlist and parameters?
4. **Approval:** can anything be sent without human approval, or after an edit the marketer didn't approve? Is the audience fixed at approval, so nobody can be added later?
5. **Duplicate sends:** can one person get the same message twice through repeated approvals, several workers, an expired lease, a crash or a retry? Does every retry reuse the same idempotency key?
6. **Consent:** can a message reach someone without consent for that channel? Is consent checked when building the audience and again right before every send, including retries?
7. **Rate limit:** can any send attempt, including retries, skip the shared limit or ignore `Retry-After`? Are both formats, seconds and HTTP date, handled, and also a missing or invalid value? Does the limit hold with several workers?
8. **Length limits:** are SMS (160) and subject (80) checked for every recipient after variables are filled in?
9. **Date windows:** do all audience queries start from the saved date instead of the current time? Do purchases after that date only remove people, up to approval?
10. **Broad audiences:** does the backend require the extra confirmation, also when the API is called directly?
11. **Unsupported criteria:** do they always block approval until resolved?
12. **Default channel:** is email used when the brief names no channel?
13. **No setup needed:** do the app and tests still work without `.env` or an API key? Does `make test` need only Docker, with no local Go or Node?
14. **Changed address:** if a phone number or email changes after approval, is that person skipped instead of messaged at the old or new address?
15. **Retry limits and uncertain sends:** do retries stop at the plan's attempt and time limits? After a timeout or dropped connection, is the final status `unknown` and not `failed`?
16. **Requests from other websites:** is every request that changes data rejected when it comes from another website?

## Verdicts
- **Protected:** you followed every path and found no way around it. Only use this if you can list every entry point you checked, such as API routes, workers and commands. If you skipped one, use Unclear.
- **Gap:** you found a path without protection, or a finished step is missing it.
- **Untested:** the protection works, but no test would catch its removal.
- **Not due yet:** the plan builds it in a later step. This is not a problem.
- **Unclear:** you could not confirm it by reading. Say what would settle it.

## Report
Start with a table of every risk checked: risk, verdict, and the main file and line that proves it. Below the table, list for each Protected risk every entry point checked, with file and line.

Then list each Gap, most severe first (Critical, High, Medium, Low), followed by Untested and Unclear items:

### [Severity] Short title
- **Where:** `path/to/file.go:42`
- **Path:** the steps from the starting point to the problem.
- **Solution:** a specific fix, and the test that would catch it.

### Missing or different from the plan
List what steps 1 and 3 found: what the plan or brief says, what the code or plan does instead, and where. Don't repeat items already listed as a Gap. If there are none, say so.

Do not invent gaps. If there are none, say so clearly. End with what reading the code can't prove, such as real timing under load.
