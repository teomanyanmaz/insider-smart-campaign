# Risk audit: findings and fixes

`/risk-audit` was run on 2026-12-28 at commit `f70eeb3`, after step 6. It checked 16 risks and steps 1, 2, 3, 4 and 6. Every finding below was then checked again against the code and docs.

**Result:** one low-severity gap and five differences in the plan and docs. Nothing promised for the finished steps was found missing. Sending, retries and the rate limit aren't built yet, so they weren't audited.

| # | Finding | Type | Fix when | Status |
|---|---|---|---|---|
| 1 | Another website can reach the API through DNS rebinding | Gap, Low | - | Accepted, not fixed |
| 2 | A message that may have arrived can end as `failed` | Plan | Steps 7 and 8 | Fixed |
| 3 | A message that may have arrived can end as skipped | Plan | Step 7 | Fixed |
| 4 | The docs disagree on when audience editing is built | Docs | Now | Fixed |
| 5 | The plan gives the wrong request size limit | Docs | Now | Fixed |
| 6 | The README describes an old start page | Docs | Now | Fixed |

## 1. Another website can reach the API through DNS rebinding

**Where:** [server.go:42-48](../internal/httpapi/server.go#L42-L48)

**Problem:** the cross-origin check compares the website's address with the address the request was sent to. An attacker can make both the same:
1. The marketer opens `http://evil.example:8080` while the app is running.
2. The attacker then points `evil.example` to `127.0.0.1`, so the page's requests reach our API.
3. The browser and our check both see one website, so the requests are allowed.
4. The page can read a campaign and approve it without the marketer. Reading it also gives the number to type for a broad audience.

It is low because the app runs locally with fake users, the attacker has to use the same port, and some browsers may block it.

**Decision (2026-12-29):** not fixed. The case doesn't ask for it, and the app runs locally with fake users. The fix below was built and removed again, because it made the tests and the later browser test more complicated than the risk is worth. The README lists it as a limitation.

**Possible fix:** answer 403 when the request's host name isn't `127.0.0.1` or `localhost`. Allow any port, because `API_PORT` can change it. The check goes around the existing one and covers every route, including reads.

```go
func localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if name, _, err := net.SplitHostPort(host); err == nil {
			host = name
		}
		if host != "127.0.0.1" && !strings.EqualFold(host, "localhost") {
			writeError(w, http.StatusForbidden, "unknown host")
			return
		}
		next.ServeHTTP(w, r)
	})
}
```

**Tests**
- `POST /api/campaigns/7/approval` with the host `evil.example:8080` gives 403 and never reaches the store. Test it with `Sec-Fetch-Site: same-origin`, and with only a matching `Origin`, because browsers leave out `Sec-Fetch-Site` on plain HTTP sites.
- `GET /api/campaigns/7` with that host also gives 403.
- `127.0.0.1` and `localhost` work, with and without a port.

**Watch out for**
- Existing Go tests send requests to `example.com`, the default of `httptest.NewRequest`. They need a local host name. Their expected results stay the same.
- The browser test in step 9 runs in a container. If it opens the app as `http://api:8080`, it is rejected. It can share the API container's network and use `127.0.0.1` instead.

## 2. A message that may have arrived can end as `failed`

**Where:** [PLAN.md:134](PLAN.md#L134), which conflicts with [DECISIONS.md:36](../DECISIONS.md#L36)

**Problem:** the plan only looks at the last result. Example: the provider accepts attempt 1, but the connection drops. Attempts 2 to 5 get a 5xx. The message ends as `failed`, although the person may have received it. The same happens if a later attempt gets another 4xx or passes the 15-minute limit.

**Fix:** remember uncertainty for the whole message, not only for the last attempt.
- Add a column to `messages`, such as `maybe_delivered`, false by default.
- Set it to true just before each request. If the provider clearly refuses (429, 5xx or other 4xx), put back the value from before that attempt.
- A timeout, dropped connection or worker crash leaves it true.
- When a message ends without being accepted, it becomes `unknown` if the column is true.

This costs one extra write per message, which is fine at 90 messages per second. It assumes that a 5xx means "not accepted", as the plan already does.

**New text for PLAN.md:134:** "If any attempt may have been accepted (timeout, dropped connection or worker crash) and no later attempt succeeds, the final status is `unknown`, not `failed`."

**Tests**
- Accept-then-drop followed by only 5xx → `unknown`.
- Accept-then-drop followed by another 4xx, or by the 15-minute limit → `unknown`.
- Only 5xx → `failed`.
- Accept-then-drop followed by a success → `sent`, with one delivery at the provider.

## 3. A message that may have arrived can end as skipped

**Where:** [PLAN.md:131](PLAN.md#L131), [PLAN.md:135-136](PLAN.md#L135-L136)

**Problem:** if consent is withdrawn after an uncertain send, the plan says `unknown`. It has no such rule for a changed address. That person would be shown as skipped, although the message may have reached the old address.

This can already happen in step 7: a worker sends a message and crashes before saving the result. The next worker sees the new address and skips it.

**Fix:** use the column from finding 2 for both cases. Never send again, and choose the status like this:

| | Surely not delivered | May have been delivered |
|---|---|---|
| Consent withdrawn | `skipped_consent` | `unknown` |
| Address changed | `skipped_address` (suggested name) | `unknown` |

Because of the crash case, the column should be added in step 7, not step 8.

**New text for PLAN.md:131:** "If consent is withdrawn or the address changes before retrying an uncertain send, we don't resend and the status is `unknown`."

**Tests:** all four cases in the table, and a worker that crashes after sending, followed by an address change.

## 4. The docs disagree on when audience editing is built

**Problem:** it was moved to after step 5, but three places still say "after step 7". The next developer or agent could build it too early.

**Fix:** replace "After step 7" with "After step 5" in:
- [PLAN.md:369](PLAN.md#L369), the `POST /api/campaigns` row
- [DECISIONS.md:65](../DECISIONS.md#L65), "A brief without an audience is not 'all users'"
- [DECISIONS.md:79](../DECISIONS.md#L79), "A changed brief makes a new draft"

## 5. The plan gives the wrong request size limit

**Where:** [PLAN.md:375](PLAN.md#L375), [campaign.go:18-20](../internal/httpapi/campaign.go#L18-L20)

**Problem:** the plan says campaign requests over 64 KB get 413. The code allows 128 KB on purpose, so that a text that is too long gets a clear message instead of a technical error. The 64 KB limit for `/api/segment/preview` is correct.

**Fix:** change the plan, not the code: "413 over 128 KB, which leaves room to report texts that are too long".

## 6. The README describes an old start page

**Where:** [README.md:38](../README.md#L38)

**Problem:** it says the start page shows whether the API and database are working. The start page is now "New campaign", so someone following the README may think that the setup failed.

**Fix:** "Go to **http://127.0.0.1:8080** in your browser. The **New campaign** page opens. To check the setup, open **System status** in the menu: the API and Database should both say **Working**."

## Suggested order

1. Fix the docs: findings 4, 5 and 6. Done.
2. Update the plan for findings 2 and 3, because they affect the database changes in step 7. Done.
3. Build step 7 with the new column, and step 8 with the retry cases.
4. Finding 1 is accepted and not fixed.
5. Run `/risk-audit` again after steps 7 and 8, and before delivery.

## Decisions

Approved on 2026-12-28.

- **Finding 1:** first planned for step 8, then accepted on 2026-12-29.
- **Findings 2 and 3:** the column is `maybe_delivered`, and the status for a changed address is `skipped_address`.

## What this audit doesn't prove

- It only read the code. It didn't run the tests, the app or a fresh clone.
- Approval time and behaviour under real parallel load were not measured.
- DNS rebinding was not tried in a browser.
- Not every file was opened. The main ones skipped are the mock AI's phrase, group and text files in `internal/llm/`, and some small Vue components and tests.

## Security scan before delivery

On 2026-12-30, the `claude-security` plugin scanned the whole repository at commit `3ca1c81`, at medium effort. It reported one medium and four low findings. Each was then checked in the code or tried on a separate copy of the app.

| Finding | Severity | Result |
|---|---|---|
| Another website can reach the API through DNS rebinding (reported twice) | Medium, Low | Same as finding 1. Still accepted. The README now says what such a website could do |
| Anyone who can reach the port can approve campaigns, because there is no login | Low | Accepted. Only this computer can reach the port, and a login is out of scope |
| Anyone who can reach the port can change consent, and nothing records who did | Low | Accepted. The consent list is there to show what happens when consent is withdrawn. Listed in the README |
| The link check missed domains such as "evil.कॉम", and took "ア・shop.com" for "shop.com" | Low | Fixed, with tests |

The scan couldn't read the git history, so all commits were searched for common key formats. None were found.

**Dependencies:** `govulncheck` found nothing, and `npm audit` found nothing in what is shipped. It reports 5 moderate problems in `@vue/test-utils` and the packages it uses. They only run in our tests, and npm's fix would install an older version, so they stay.
