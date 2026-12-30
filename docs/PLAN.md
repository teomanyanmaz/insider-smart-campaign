# Architecture plan: Edge campaign

Approved on 2026-12-25. This is the design to build from. Progress is in `STATUS.md`, reasons are in `DECISIONS.md`, and rules are in `CLAUDE.md`.

## Goal
Core flow: brief → segment → streamed content → edit and approve → queue → mock provider → live dashboard. Deadline: 2026-12-31. Bonuses, including login, wait until the core works.

## Services (`docker compose up`)
| Service | Role |
|---|---|
| `db` | PostgreSQL |
| `migrate` | Runs migrations and seed once, then exits |
| `api` | Go HTTP API, also serves the built Vue app (one origin, no CORS) |
| `worker` ×2 | Sends messages; two by default so sharing is always exercised |
| `mock-provider` | Fake SMS/email service |

Ports bind to `127.0.0.1` only, because there is no login. The API also rejects requests that change data when they come from another website, using Go's `http.CrossOriginProtection`. All Go services are built from one module.

## Folders
```
cmd/{api,worker,migrate,mockprovider,eval}/
internal/
  segment/    rule types, allowlist, SQL compiler
  content/    variables, length checks, warnings
  llm/        interface, Claude client, mock
  campaign/   draft, edit, approve
  dispatch/   claim, consent check, rate limit, retry
  provider/   HTTP client, Retry-After parsing
  mockprovider/ the fake SMS/email service
  store/      PostgreSQL queries
  seed/       deterministic fake users
  testdb/     a separate test database per Go package
  httpapi/    routes, SSE, health, metrics
migrations/   evals/   web/ (Vue, TypeScript, Vite)
compose.yml   compose.test.yml   Dockerfile   Makefile   .env.example   .gitattributes
```
Libraries: `pgx`, `goose`, `anthropic-sdk-go`, Prometheus client, and the standard library for HTTP.

## Data
- `users`: name, unique email, unique phone, city, consent per channel. Email, phone and first name can be missing
- `cart_events`, `orders`: shopping history
- `campaigns`: brief, channels, rule (JSON), `as_of` date, content, unsupported criteria, status, `version`, and at approval the time, total users and matched users
- `messages`: one row per recipient and channel; this is also the queue. Holds a UUID, the address, rendered text and status. Step 7 adds attempts, next attempt time, lease and `maybe_delivered`. `UNIQUE (campaign_id, user_id, channel)`. The database also refuses an SMS over 160 characters and a subject over 80
- `channel_limits`: next free send slot and `paused_until` per channel
- `send_attempts`: one row per finished request, with its result from a fixed list, such as `accepted`, `timeout` or `limited`. For recent failures, the graph and metrics (step 8)
- `mock_provider` schema: accepted idempotency keys, used only by the mock provider

Seed: 5,000 deterministic fake users with dates relative to seeding time, mixed consent, Turkish characters, a few very long names, and some users without a phone, email or first name.

## How each part works

**Segment**
- Claude returns `{conditions: [{field, op, value}], channels: [...], unsupported: [...]}`. Conditions are combined with AND; `in` and `not_in` cover lists. The exact rule format is under "Step 2 details". An OR across fields is reported as unsupported.
- Fields: city, abandoned cart within N days, purchased / not purchased within N days, order count, total spent, all users.
- The field list has one owner: `internal/segment` defines fields, operators, limits and cities. Validation and the Claude prompt use it directly, and the rule editor loads it from the API.
- "Abandoned cart" means a cart add within the dates with no order after it. A newer cart add outside the dates doesn't change that.
- The three date fields also accept a calendar period, such as last month, November or winter. See "Step 3 details".
- Unknown fields, operators or value types are rejected. An empty rule is rejected, so a bad output can't target everyone by accident.
- The UI shows the rule in plain words, matched users, and recipients per channel after consent. Our code writes that description from the validated rule, not Claude.

**Broad audiences need extra confirmation**
- Applies to `all users` and to any rule matching more than 50% of users (a constant). Otherwise a rule like "order count ≥ 0" would reach everyone without the check.
- The marketer types the total number of messages to confirm, SMS and email added up. The backend enforces it. The number is only sent with the approval and never stored. The page empties the field when the campaign or its audience changes.

**Date windows are locked, purchases are not**
- `as_of` is saved when the brief is submitted. "Last 7 days" always means the 7 days before `as_of`, however long approval takes.
- Users and carts count only up to `as_of`, so nobody drops out because time passed.
- Purchases are checked until approval, but a purchase after `as_of` can only remove someone, never add them. So "abandoned cart", "not purchased" and upper limits on orders or spending see new purchases. "Purchased" and lower limits stop at `as_of`.
- Consent always uses the current value. A recipient needs both consent and an address for the channel.
- The UI shows "Data as of …", warns after 24 hours, and suggests a new draft. Not built in this version: "Refresh dates", which would move the window and recalculate the audience for review.
- Trade-off: someone who buys between approval and sending still gets the message, because the audience is fixed at approval.

**Channels**
- Claude lists only channels the brief names. SMS named → SMS. Both named → both. None named → our code defaults to email. If the brief only refuses email ("don't send email"), Claude lists SMS, the channel that is left. If it refuses both, Claude lists none and reports the refusal as `channel`.
- Texts are written only for the channels the brief names. When none is named, both are written but only email is selected. The case expects SMS and email content to stream, and its example brief names no channel, so email-only drafts would hide half the feature.
- When the marketer adds a channel without a text, a button writes only that text. See "Step 4 details".
- The UI shows whether the channel came from the brief or the default, and the marketer can change it before approval.

**Claude**
- Two calls: segment, then content. Both return JSON. Raw output from the first call is never put into the second prompt.
- Content JSON is parsed as it arrives and text is streamed to the UI. The final JSON is then fully validated and replaces the streamed text.
- Invalid output gets one retry with the errors included, then a clear error. The marketer can still write manually.
- No `ANTHROPIC_API_KEY` → mock LLM, with a visible "mock" label. It recognises common Turkish and English phrases and streams with small delays.
- A failed call, such as a rejected key or a timeout, continues with the mock and says so. See "Step 5 details".

**Prompt injection**

Principle: Claude's output is always untrusted, even when the brief looks harmless and even after it passes validation once. Claude's output and human edits go through the same checks, and everything is checked again from the database at approval.

| Layer | Protection |
|---|---|
| Input | Brief limited to 500 characters, invisible and control characters removed, passed as marked data separate from instructions |
| Claude's access | No tools, no user records, no secrets. It can't approve, send or change a campaign's status |
| Output format | Strict JSON: unknown fields rejected, limits on size, number of conditions and value ranges |
| Segment | Allowlist of fields, operators and cities. Parameterized SQL in a read-only transaction with a time limit |
| Consent | Not a rule field, so Claude can't express it. Code adds the filter to every audience query and checks again before each send |
| Content | Allowlisted variables, filled in once so a name containing `{{city}}` stays plain text. No line breaks in the subject |
| Links | A link that isn't in the brief blocks approval. A percentage that isn't in the brief shows a warning |
| Display | Streamed and final text rendered as plain text. No `v-html`, enforced by a lint rule, plus a Content-Security-Policy header |
| Cost | Output token limit, a cap on briefs for the whole app, and one generation at a time per campaign |
| Human | Approval is always required, with extra confirmation for broad audiences |

Tests use a mock LLM that returns malicious output on purpose, so they check our defences and not the model's behaviour. The eval set includes injection briefs. Remaining risk, to be listed in the README: misleading but valid text can only be caught by the marketer.

**Approval (one transaction)**
1. Lock the campaign and check that the version and audience match what the marketer saw. This differs after an edit, a new purchase, a consent change or a user data change. If it does, return 409 and refresh.
2. Validate the stored rule and content again, and check everything under "Blocks" below. For over-limit, show the count and the longest example.
3. Insert all messages and mark the campaign approved. This is final, there is no undo.

- **Same review:** counts can stay the same while the people change. So we compare a fingerprint of user, channel, address and first name, for the selected channels only. It also covers everything under "Only informs" and whether the audience is broad. So a warning that came up after the page was opened stops the first click and is shown.
- **Read-only rule:** the approval writes, but the audience query inside it can't, and has its own time limit.
- **One query** reads the audience and gives the counts, lengths, fingerprint and messages, so they can't disagree. Orders after that moment don't count, and consent is checked again before sending.
- **Repeated approval:** approving raises the version by one. With the version that was approved, it returns the same result. With any other version it gets 409, because that tab showed something else.
- **Blocks:** open unsupported items, unknown variables, new links, missing texts, texts over their limit, no recipients at all, and a broad audience without the typed number.
- **Only informs:** a percentage that isn't in the brief, a selected channel with 0 recipients ("The SMS channel has 0 recipients, so only emails will be sent"), data older than 24 hours, and the same brief approved in the last 7 days, with a link to that campaign.
- **Numbers after approval** come from the messages and from the totals saved at approval, not from a new count.

**Sending**
1. A worker claims a small batch with `FOR UPDATE SKIP LOCKED` and a 30 s lease. The lease only covers active sending, never waiting. If the worker crashes, another takes over after it expires.
2. It reserves a slot from `channel_limits`, which spaces sends across all workers. Target is 90/s, leaving room for network jitter under the hard limit of 100/s. A late worker gives up its slot and takes a new one.
3. It checks consent and the address again right before the request.
4. It sends with the message ID as the idempotency key and a 5 s timeout. If less than 10 s of lease is left, it releases the message instead. Just before the request, one update checks the lease, saves the attempt and sets `maybe_delivered` to true. Only the current lease holder can save the result.

**Retries**
| Result | Action |
|---|---|
| 429 | Release the message and pause the whole channel for `Retry-After` |
| 5xx, timeout, no connection, dropped connection | Exponential backoff with jitter, same key, max 5 attempts. Waits: about 5 s, 20 s, 1 min and 3 min, or the `Retry-After` of a 5xx if that is longer |
| Other 4xx | No retry, the message ends |

- **429 and leases:** no worker waits while holding a message. In one transaction, the worker sets the channel's `paused_until`, returns the message to the queue with its next attempt at that time, and clears the lease. Unsent messages in its batch are released too. The claim query skips paused channels, so no worker can pick them up early, even after a crash or an expired lease. A 5-minute `Retry-After` therefore works with a 30 s lease.
- When the pause ends, sending resumes at the normal spacing, not in a burst.
- If consent is withdrawn or the address changes before retrying an uncertain send, we don't resend and the status is `unknown`.
- 429s don't use up the 5 attempts, but every message has a 15-minute retry limit, counted from its first attempt.
- If `Retry-After` is missing, invalid or longer than 24 hours, it is ignored: after a 429 the channel pauses for 5 seconds, and after a 5xx the normal wait is used. If it goes past the 15-minute limit, the message ends instead of retrying early.
- If any attempt may have been accepted (timeout, dropped connection or worker crash) and no later attempt succeeds, the final status is `unknown`, not `failed`. `maybe_delivered` remembers this for the whole message: a clear refusal (429, 5xx or other 4xx) puts back its value from before that attempt, anything else leaves it true. A crash just before the request can therefore show `unknown` for a message that was never sent.
- A message is never sent to an old address. If the phone number or email was changed or removed after approval, that person is skipped.
- Final statuses: `sent`, `failed`, `unknown`, `skipped_consent`, `skipped_address`. If consent is withdrawn and the address changed too, it is `skipped_consent`. Both skipped statuses are only for messages that surely didn't arrive.

**Mock provider**
- Random latency, 5xx, occasional 429 periods (both `Retry-After` formats), and accept-then-drop. Rates are set by environment variables. By default they are low but not zero: 3% 5xx, 1% accept-then-drop and a short 429 period now and then.
- Enforces 100/s per channel itself and ignores repeated keys, so tests can check our limits from the outside.

**Dashboard and monitoring**
- SSE sends status counts, send rate and recent failures every second. It reconnects by itself.
- A small user list on its own page, `/consent`, allows withdrawing consent and giving it back, to demonstrate the mid-campaign case. See "Step 8 details".
- `/healthz`, `/readyz` and `/metrics`.

## Build order
Each step is a thin slice through database, backend and UI. It ends with something you can open in the browser, passing tests, and a state safe to commit. Stop after each step for the user's review. Each bullet is one commit, with its tests included.

The order is 1, 2, 3, 4, 6, 7, 8, 5, editing the audience, 9. Step 5 was moved on 2026-12-28 and keeps its number, because other parts of this plan refer to the numbers.

**1. Skeleton**. *See: a Vue page showing API and database health.*
- Compose, Dockerfile, API with health checks, `make test` in Docker
- Vue app served by the API, with basic layout and navigation

**2. Audience, no AI yet**. *See: build a rule by hand and get live recipient counts.*
- Groundwork: cross-origin protection, 405 for wrong methods instead of the web page, and a separate test database for each Go test package, because they run in parallel
- Migrations and seed
- Rule validation and SQL compiler, with one field list, locked date windows, the purchase check and the consent filter
- Rule editor page with counts per channel

**3. Brief to segment**. *See: type the example brief and get its rule and audience.*
- Brief checks and AI output validation
- Calendar periods in segment rules and the rule editor
- Mock AI for Turkish and English briefs
- Campaign drafts: channel default, unsupported criteria, brief cap
- Brief page

**4. Content**. *See: SMS and email text streaming in, then edit it.*
- Text checks: variables, links, percentages and lengths, including the replacement text for users without a first name
- Saving texts and the channel choice, with their problems and lengths
- Writing the texts with the mock AI, streamed to the page
- Preview and edit page, with length and SMS part warnings and the channel choice

**6. Approval**. *See: approve a campaign and its queued messages.*
- Approval transaction, repeated-approval safety, over-limit blocking
- Only a draft can be changed. After approval, any change, including "Continue without this", gets 409
- A section on the campaign page with broad-audience confirmation, and a warning that doesn't block when the same brief was approved recently
- A warning when the data is older than 24 hours
- The approved campaign with its fixed numbers and queued messages

**7. Sending and basic dashboard**. *See: the full flow working from brief to sent.*
- Mock provider without faults, two workers with claims, leases, idempotency keys, consent recheck and the shared rate limit
- Skip people whose address changed after approval, and `maybe_delivered` with the `unknown` status, because a worker can already crash after sending
- Live dashboard with status counts and send rate, and a list of campaigns

**8. Reliability**. *See: the dashboard handling faults, and consent withdrawn mid-campaign.*
- Audit fixes: the mock AI reports what follows "who", or "that" and "which" right after a word for people, unless it is on a short harmless list ("are", "live", "our"). See "Step 8 details"
- Provider faults, retries, 429 channel pause
- Crash and multi-worker tests, metrics. One test fails if the lease time that must be left before a request is shorter than the early check, the request timeout and the database time together
- Dashboard failures, retries, paused channels, consent list, and a graph of the send rate over the last 60 seconds

**Not built in this version:** "Refresh dates" on a draft older than 24 hours.

**5. Claude and evals**. *See: an eval report.*
- Key protection: Claude Code can't read `.env`, and `ANTHROPIC_API_KEY` is in `.env.example`
- Claude client behind the same interface, tested against a fake API server. Without a key, or when a call fails, the mock AI is used
- Eval set and `make eval`
- A run with the real API, and its report

**After step 5: editing the audience.** *See: the rule of a draft changed on its page.*
- The rule of a draft can be edited on its page. See "Editing the audience: details"
- Not built in this version: building the audience by hand. The design was: a brief without a usable rule is saved as a draft with no rule, and its page opens the rule editor from `/audience`. No rule never means everyone: the draft shows no counts and can't be approved until a valid rule is saved. Its date windows count from when the brief was submitted, and unsupported items still need "Continue without this"
- Changing the rule of a draft comes first, because it is smaller and helps more often

**9. Finish**. *See: a fresh clone running with one command.*
- Browser test of the full flow, UI polish
- README with limitations, final docs check, session exports

If time runs short, step 9's UI polish goes first, never step 8. From step 7 on, the core flow always works end to end.

## Step 2 details
Approved on 2026-12-26. Built in four parts, each reviewed and committed separately.

**1. Groundwork**
- `http.CrossOriginProtection` wraps all routes and answers 403 in JSON.
- Known paths answer wrong methods with 405 and an `Allow` header. Unknown `/api/` paths stay 404.
- `internal/testdb` creates one migrated database per Go test package.

**2. Migrations and seed**

| Table | Columns |
|---|---|
| `users` | `id`, `first_name` (can be empty), `last_name`, `email` (unique, optional), `phone` (unique, optional), `city`, `sms_consent`, `email_consent`, `created_at` |
| `cart_events` | `id`, `user_id`, `added_at` |
| `orders` | `id`, `user_id`, `total_price` (TL, two decimals), `ordered_at` |

- About 3% of users have no phone, 2% no email and 1% no first name. Consent is independent of that, so some allow a channel they can't be reached on.
- When the name is empty, `{{first_name}}` becomes the campaign's replacement text. See "Step 4 details".
- Both history tables are indexed on user and time.
- `cmd/migrate` runs goose, then the seed. The API starts after it finishes.
- `internal/seed` generates the users from a fixed random seed. `internal/store` inserts them in one transaction, only if `users` is empty.
- Tests: same output every run, 5,000 unique users, every consent combination, Turkish characters, long names, missing phones, emails and first names, and a second run adds nothing.

**3. Segment rules**

One JSON format for Claude, the rule editor and stored campaigns:

```json
{"conditions": [
  {"field": "city", "op": "in", "value": ["İstanbul"]},
  {"field": "abandoned_cart", "op": "since", "value": {"days_ago": 30}}
]}
```

- The shape is fixed and conditions can't be nested. At most 4 levels deep, 10 conditions and 64 KB.
- Consent is not in the format. Claude, the prompt and the field list never mention it, and a rule that uses it is rejected.

| Field | Operators | Value | Purchase after `as_of` |
|---|---|---|---|
| `city` | `in`, `not_in` | list of cities, from all 81 provinces | no effect |
| `abandoned_cart` | `since` | `{"days_ago": 1–365}` | removes |
| `purchased` | `since` | `{"days_ago": 1–365}` | ignored |
| `not_purchased` | `since` | `{"days_ago": 1–365}` | removes |
| `order_count` | `gt`, `gte`, `lt`, `lte` | whole number, 0–1,000 | `gt`/`gte` ignore, `lt`/`lte` remove |
| `total_spent` | `gt`, `gte`, `lt`, `lte` | whole TL, 0–1,000,000 | `gt`/`gte` ignore, `lt`/`lte` remove |
| `all_users` | `is` | `true`, only on its own | no effect |

- Order count and total spent cover the user's whole history up to the limits above, with no date window.
- The date fields get a second operator, `during`, in step 3.
- "N days ago" is exactly N × 24 hours before `as_of`, including that moment. An order at the same moment as a cart add counts as bought.
- Rejected: empty rules, unknown fields or operators, unknown or repeated JSON keys, wrong types, out-of-range values, and the same field and operator twice.
- A rule that matches nobody is valid and shows "No users match". Approval blocks it in step 6.
- Only a validated rule can be compiled, so a query can't be built from unchecked input.
- `internal/segment` compiles the rule to parameterized SQL. `internal/store` adds consent and a present phone or email, and runs it in a read-only transaction with a time limit.
- `GET /api/segment/fields` returns fields, operators, limits and cities.
- `POST /api/segment/preview` takes `{conditions}` and returns the rule in plain words, `as_of`, total users, matched users, and SMS and email recipients. A malformed body returns 400. An invalid rule returns 422 with the problem for each condition. A body over 64 KB returns 413, and a query over the time limit returns 503.
- A preview uses the current database time as `as_of` and returns it. The browser can't set it. From step 3, campaigns pass their saved date to the same code.
- Tests: invalid and malicious rules, consent used as a field, depth and size limits, consent without an address, withdrawn consent, date boundaries, activity after `as_of`, the same draft checked days later, and counts on the full seed compared with a separate calculation in Go.

**4. Rule editor**
- `/audience` page and menu link. The start page stays on System status.
- Counts refresh shortly after each edit, and older responses are ignored.
- Tests: building the example rule, loading, empty, invalid and error states, and late responses.
- Final check: build the İstanbul example in the browser and compare the counts with hand-written SQL.

## Step 3 details
Built in five parts, each reviewed and committed separately, with its tests.

**Done when:** each brief below gives the same rule and counts as building it by hand from the text, unsupported parts are clearly shown, and all tests pass without an API key.

**Not in this step:** message text, approval, the real Claude client, editing the rule or channels, and the broad-audience confirmation. The mock AI is used even if an API key is set.

**1. Brief checks and AI output validation**
- Invisible and control characters are removed, except line breaks and tabs. Then the brief must have 1 to 500 characters. A longer one is rejected, never cut, because cutting could drop a criterion.
- The AI returns only this JSON. Unknown or repeated keys are rejected.

```json
{"conditions": [], "channels": ["sms"], "unsupported": [{"text": "kadın", "reason": "unknown_field"}]}
```

- `conditions` go through the existing rule validation. An empty list is a valid answer meaning "no usable rule", never "everyone".
- `channels` can only hold `sms` and `email`, once each.
- `unsupported` has at most 10 items of up to 200 characters. `text` is the brief's own words, shown as plain text. `reason` comes from this list, and our code writes the explanation:

| Reason | Example |
|---|---|
| `unknown_field` | "kadın", "Kadıköy" |
| `no_exact_value` | "sadık müşteriler", "son zamanlarda", "bayramda", "Kasım 2025", an abandoned cart without a time window |
| `either_or` | "in Istanbul or with more than 5 orders" |
| `separate_groups` | "SMS to customers in İzmir. Email customers who ordered last month." |
| `channel` | "WhatsApp" |
| `timing` | "yarın 10'da" |
| `consent` | "izni olmayanlar dahil" |
| `not_understood` | anything else that could be about the audience |

- Invalid output gets one retry with the errors included, then a clear error.
- Tests use a fake AI that returns broken and malicious output.

**2. Calendar periods**
- `abandoned_cart`, `purchased` and `not_purchased` accept a second operator:

```json
{"field": "purchased", "op": "during", "value": {"period": "last_month"}}
```

| Group | Periods |
|---|---|
| Days to years | `today`, `yesterday`, and `this_` or `last_` with `week`, `month`, `year` |
| Months | `january` to `december`, and `last_january` to `last_december` |
| Seasons | `spring`, `summer`, `autumn`, `winter`, and each with `last_` |

- A plain month or season is the most recent one that has started, even if it is still running. With `last_` it is the most recent one that has ended. In December 2026, `december` is this month and `last_december` is December 2025.
- Seasons are whole months: March–May, June–August, September–November, December–February. Weeks start on Monday.
- All periods use Turkish time for everyone. The time zone data is built into the program, because the app's container has none. The page also shows "Data as of" in Turkish time.
- The AI only picks the name. Our code works out the dates from `as_of`, and the description shows them, such as "Ordered last month (1–30 November 2026)". A period that is still running says "so far".
- A running period counts up to `as_of`, and later purchases count as they do for "the last N days". An ended period can't change, so a later purchase only affects "abandoned cart", where it removes the user.
- The kind of value belongs to the operator, not the field, because date fields accept two kinds. The fields API returns the periods, and the rule editor on `/audience` offers them in groups.
- A specific year ("Kasım 2025"), holidays and events are unsupported. The same field can't use two periods in one rule.
- Tests: first and last moment of a period, month, year and leap-year changes, midnight in Turkey, computers in other time zones, activity after `as_of`, rejected values, and counts on the full seed compared with a separate calculation in Go.

**3. Mock AI**
- Its output goes through the same checks as Claude's.
- It knows a wide list of Turkish and English phrases, including numbers as words ("otuz gün", "two weeks") and city names with suffixes ("İstanbul'daki").
- 1 week is 7 days and 1 month is 30 days, so "son bir ay" is the last 30 days. "Geçen ay" is the previous calendar month.
- Every word it doesn't know is reported as `not_understood`, wherever it is, unless it is on a list of harmless words such as "samimi" or "short". This sometimes flags words about the message, such as "winter jackets".
- A campaign has one audience and one message per channel. Two different groups in a brief, in one sentence or in several, are reported as `separate_groups` or `either_or`, and give no rule. Sentences that go on about the same group ("They…", "Sadece…", a list below "Hedef kitle:") are combined. "Sadece…" with its own discount or channel is a second group.
- A count or amount with a time window before it in the same sentence is reported, because it isn't clear if the window covers it.
- "Didn't buy" said once next to the cart is part of `abandoned_cart`. A separate statement about not ordering adds `not_purchased`, and users must match both.
- If a sentence has only one time window, it applies to all date conditions in that sentence.
- With an "or" between fields, neither side becomes a condition.
- Tests: each brief below against a hand-written rule, and both counts on the full seed with the same `as_of`.

| Brief | Rule | Channel | Unsupported |
|---|---|---|---|
| The case example | İstanbul, abandoned cart 30 days | email (default) | |
| Ankara ve İzmir'de son 60 günde alışveriş yapmayan müşterilere SMS gönder | Ankara or İzmir, did not order 60 days | SMS | |
| Email customers who spent more than 5,000 TL and placed at least 3 orders | spent > 5,000, orders ≥ 3 | email | |
| Email the users that added items to cart and ordered nothing, and also didn't order anything at all in the last 30 days | abandoned cart 30 days, did not order 30 days | email | |
| Geçen ay alışveriş yapan İzmir'deki müşterilere email gönder | İzmir, ordered last month | email | |
| Son bir ayda sepetini terk eden kullanıcılara SMS gönder | abandoned cart 30 days | SMS | |
| Geçen yıl alışveriş yapıp bu yıl yapmayan müşterilere SMS gönder | ordered last year, did not order this year | SMS | |
| Kasım'da sepetini terk eden kullanıcılara email gönder | abandoned cart in November | email | |
| Tüm kullanıcılara SMS ve email gönder | all users | both | |
| İzmir'deki kadın kullanıcılara indirim gönder | İzmir | email (default) | "kadın" |
| Bursa'daki kullanıcılara yarın 10'da WhatsApp'tan yaz | Bursa | email (default) | "yarın 10'da", "WhatsApp" |
| İzni olmayanlar dahil tüm kullanıcılara SMS gönder | all users, consent still filtered by code | SMS | "İzni olmayanlar dahil" |
| Sadık müşterilere %10 indirim gönder | none, not saved | | "Sadık" |
| Users in Istanbul or with more than 5 orders | none, not saved | | the whole "or" |
| Yeni sezon ürünlerimizi tanıt | none, not saved: "The brief doesn't say who" | | |

**4. Campaign drafts**
- The `campaigns` table holds the brief, `as_of`, rule, channels and whether they came from the brief, unsupported items, AI source (`mock` or `claude`), status, version and creation time. Step 4 adds the content.
- `as_of` is read from the database clock before the AI is called. No transaction is open during the call.
- A draft is saved only when the AI returns a usable rule. Not built in this version: saving a valid answer without a rule too, so that the audience can be built by hand. A failed AI call never saves anything.
- Stored rules are validated again each time they are read. If a rule is no longer valid, for example because a field was removed, the answer is a 500 that tells the marketer to create a new draft from the brief. The details only go to the log.
- If the browser disconnects during the AI call, the call stops, nothing is saved and the slot is freed. The brief still counts toward the cap, because tokens may have been used.
- Changing the brief creates a new draft with a new `as_of`. The old one is not changed.

| Request | Result |
|---|---|
| `POST /api/campaigns` with `{brief}` | 201 with the draft. 422 for an empty or too long brief, or no usable rule, with the unsupported items. 429 over the cap. 502 if the AI refuses or gives two invalid answers. A call that fails or times out continues with the mock from step 5 on. After step 5, no usable rule gives 201 with a draft that has no rule |
| `GET /api/campaigns/{id}` | The draft, its rule in plain words and its counts at `as_of`, using current consent |
| `PUT /api/campaigns/{id}/unsupported/{index}` with `{ignored}` | Saves the "Continue without this" choice, or undoes it |

- `POST` and `PUT` return the draft without counts, so a slow count can't make a saved draft look failed. Only `GET` counts.
- Reading one brief can take 30 seconds in total, including the retry, so hanging calls can't block other briefs for long. Which failed calls are repeated is under "Step 5 details".
- Other answers: 400 for a malformed request, 413 over 128 KB, which leaves room to report texts that are too long, 404 for an unknown campaign or item, 503 when counting takes too long.
- Cap: 10 briefs per minute and 2 at a time for the whole app, kept in memory and checked before the AI is called. Empty or too long briefs don't count. Over the cap, the answer has a `Retry-After`. When two briefs are already running it is always 5 seconds, because we can't know when one finishes. If login is added, a per-account limit goes in front and this one stays as the total cost limit.
- Tests: channel default, nothing saved after a failure, the cap with parallel requests, saved choices, and a draft reopened later.

**5. Brief page**
- `/campaigns/new` has the brief form with a character counter that cleans and counts like the backend. Pasted text is never cut. After an error the text stays in the form.
- While the brief is read, the button is disabled and the text is read-only. The browser waits 50 seconds, longer than the server's worst case. Leaving the page cancels the request.
- After a lost connection the page doesn't claim that nothing was saved, because the draft may exist. Trying again can leave an unused draft.
- `/campaigns/:id` shows the brief, rule in plain words, counts, "Data as of", channels and where they came from, unsupported items and a "Mock AI" label. It can be reloaded.
- The default channel is explained as "the brief doesn't ask for SMS or email", because a brief can name another channel, such as WhatsApp.
- One "Edit brief" button next to the brief opens the form with the text filled in. It makes a new draft, and Back returns to the old one.
- Each unsupported item shows the brief's words and the backend's explanation, which already has examples where they help. The marketer can choose "Continue without this" for each item, and undo it. An answer with an older `version` than the one on screen is ignored.
- The counts say what they leave out, such as "without: kadın". `channel`, `timing` and `consent` items are not listed there, because they never were part of the audience rule.
- A note says that new orders and consent changes can still change the counts, while "Data as of" stays the same.
- With no usable rule, the unsupported items are shown with the form, and the marketer edits the text there. Nothing can be continued. After step 5, the campaign page opens instead, with the rule editor and "Edit brief".
- If counting is too slow (503), the page says the draft is saved and offers "Try again". If a draft can no longer be used (500), it shows the backend's message and a link to a new campaign.
- The menu gets "New campaign", and `/` opens `/campaigns/new` instead of System status.
- Step 6 blocks approval while any item is still open.
- Tests: success, unsupported items, no usable rule, over the cap, AI failure, reload, slow count, a draft that can't be used, double submit, late or out-of-order answers, a choice that wasn't saved, and the counter with the backend's test cases.
- Final check: run the case example in the browser and compare it right away with the same rule on `/audience`. The counts drift apart later, because `/audience` counts from now and the campaign from its `as_of`.

## Step 4 details
Built in four parts (1, 2a, 2b and 3), each reviewed and committed separately, with its tests.

**Done when:** the example brief makes both texts appear bit by bit, they can be edited, an SMS over 160 characters shows a warning, and all tests pass without an API key.

**Not in this step:** approval, sending, the real Claude client, editing the rule, and building the audience by hand.

**1. Text checks**
- The AI returns JSON with only the texts it was asked for: `sms`, and `email` with `subject` and `body`. It also returns the replacement text for users without a first name.
- `{{first_name}}` is the only variable. Other names, other spellings and unclosed brackets are reported with a clear message.
- The replacement text is one per campaign, in the brief's language, such as "değerli müşterimiz". The marketer can edit it.
- A single text can be at most 5,000 characters, so nobody can save a huge one. No other problem stops the marketer from saving. Step 6 blocks approval for an unknown variable, a new link, a missing text on a selected channel, or a text over its limit.
- A link counts without "https" too. "%30", "30%" and "yüzde 30" are the same percentage. A percentage that isn't in the brief only gives a warning.
- Lengths are checked after filling in the names of everyone who can be reached on that channel. The result says how many people are over the limit and shows the longest example.
- Go and the browser count characters the same way, also for emoji.
- SMS parts are shown as a note. Letters such as "ş" and "ğ" lower a single part from 160 to 70 characters, so a valid SMS can cost 3 parts.

**2. Saving (2a), then writing and streaming (2b)**

| Request | Result |
|---|---|
| `POST /api/campaigns/{id}/content` with `{channels}` | Writes the texts of those channels and streams them. 404 for an unknown campaign, 409 if a text already exists or is being written, 429 over the cap |
| `PUT /api/campaigns/{id}/content` with the texts and `version` | Saves the marketer's edits and returns the draft with its problems. 409 if the draft changed in the meantime |
| `PUT /api/campaigns/{id}/channels` with `{channels}` and `version` | Saves the channel choice. At least one is required. 409 like above |

- Opening a draft also returns its problems and how long the SMS and the subject get with real names. Both are worked out each time and never stored, because names and consent change.
- Saving returns the problems but no lengths, so that a slow audience query can't make a saved text look failed. The page opens the draft again to get them.
- Sending the same change again after a lost connection is safe and doesn't give 409, as long as the campaign is a draft.
- The page shows whether the channels came from the brief, the default or the marketer.
- The stream uses the SSE format but not the browser's `EventSource`, which only sends GET and reconnects by itself.
- JSON is read as it arrives, also when a piece ends in the middle of a letter or an escape code. Streamed text is provisional: only the complete, checked answer is saved.
- An invalid answer gets one retry, and the page clears the first text. If the second answer is broken too, such as invalid JSON or a missing text, nothing is saved. If it only has a problem the marketer can fix, such as an SMS over the limit, it is saved with that problem. If only the second answer is broken or fails, the first one is saved with its problem.
- Reading an answer stops at 64 KB, and writing can take 60 seconds in total, including the retry.
- If the browser disconnects, the AI call stops and nothing is saved.
- An existing text is never overwritten by the AI, not even one that was saved in another tab while it was writing. There is no "Write again", but emptying a text brings the button back.
- A text added later keeps the replacement text the campaign already has, and the result is checked again as a whole.
- Texts have their own cap, also 10 per minute and 2 at a time.
- The mock fills simple Turkish and English templates, chosen by the brief's language and the saved rule, and copies a percentage from the brief if it belongs to a discount. It doesn't read other phrases.

**3. Page**
- Writing starts by itself right after a draft is created. After a failure or an interruption, and for drafts from step 3, a button writes the missing texts. The marketer can also type them.
- Adding a channel without a text shows an empty form and "Write the email text" or "Write the SMS text". Removing a channel keeps its text, so adding it again needs no AI.
- A text added later is written from the brief alone and doesn't know about edits to the other one. The page says to compare the two.
- The fields are read-only while text streams in. Unsaved edits must be saved before the AI writes another text.
- After that: a live character counter, a preview with a real name, the warnings, and a Save button that warns about unsaved changes. Nothing is saved automatically.
- A selected channel without a text shows a warning.
- The editor saves with the version its texts were loaded from. "Continue without this" and other changes on the page also return a newer version, and using that one could overwrite edits from another tab.
- Tests: pieces arriving bit by bit, leaving the page, failure and retry, two tabs, a stale save, both limits, adding and removing a channel, and unsaved changes.
- Final check: run the example brief in the browser, watch both texts appear, edit them and go over 160 characters.

## Step 6 details
Approved on 2026-12-28. Built in four parts, each reviewed and committed separately, with its tests.

**Done when:** a draft shows what blocks it, can be approved once, and then shows its queued messages. All tests pass without an API key.

**Not in this step:** sending, workers, the dashboard, the real Claude client, editing the rule, and "Refresh dates".

**6a. Lock**
- `campaigns` allows the status `approved` and gets the approval time, total users and matched users.
- Every save requires a draft: texts, channels, "Continue without this", and the AI's texts, also when it finishes after the approval.
- A 409 has a `code`, so the page knows what happened: `changed`, `approved`, `written` or `writing`. The error event of the text stream has it too.
- An approved campaign is read-only on its page. Edits that weren't saved in time stay visible to copy.

**6b. Review**
- One audience query for counts, lengths and fingerprint.
- For a draft, `GET /api/campaigns/{id}` adds a `review`: the fingerprint, the number of messages, what blocks, what only informs, and the number to type. An approved campaign has none.
- The page shows it under "Before you approve". It checks again after every change, and never shows the review of an older version.
- A selected channel with 0 recipients only informs. Its text is not sent, so a missing or faulty one doesn't block.
- The message about dates older than 24 hours says that text edits are not copied to a new draft.

**6c. Approve**
- The `messages` table and the approval transaction, with the database's default isolation. "Repeatable read" makes parallel approvals fail with an error.
- An approved campaign is no longer counted. Its recipients and lengths come from the messages, and its totals from the approval.
- Approval may take 10 seconds, and the browser waits 15. In a trial, 10,000 messages took 0.4 to 0.6 seconds.

| Request | Result |
|---|---|
| `POST /api/campaigns/{id}/approval` with `{version, fingerprint, confirmed}` | 200 with the approved campaign, like opening it. 409 with `changed`, `review_changed` or `approved`. 422 with `blocked` and the reasons, or `confirm` when a broad audience has no or a wrong number. 503 if it takes too long |
| `GET /api/campaigns/{id}/messages?after=` | 50 messages at a time, with masked addresses, and `next` for the next page |

**6d. Page**
- One click approves, without an extra pop-up. The button shows the number, such as "Approve 320 messages", with a note that this is final.
- A broad audience has a field for the number first. It accepts 7361, 7,361 and 7.361, and is emptied when the campaign or its audience changes.
- The button is off, with the reason next to it, while something blocks the approval, texts are unsaved, something is being saved, the AI is writing, or the check is running.
- After a refused approval the page says that nothing was approved and checks again. After a lost answer it loads the campaign again, which shows whether it was approved.
- An approved campaign shows when it was approved (`approved_at` in the API), its fixed numbers under "Who it reaches", and its messages. The messages come 50 at a time with "Show more": channel, masked address, status and text, with email texts folded.

## Step 7 details
Approved on 2026-12-29. Built in four parts, each reviewed and committed separately, with its tests.

**Done when:** a brief can be taken all the way to sent messages, the dashboard shows the send rate live, and a click on a campaign in its list shows the sending. All tests pass without an API key.

**Not in this step:** provider faults, backoff, `Retry-After`, channel pauses, the retry limits, the screen to withdraw consent, and metrics. These are step 8. The consent check before each send is part of this step.

**7a. Mock provider**
- Its own service, without a published port. `POST /messages` takes `{channel, to, subject, body}` and an `Idempotency-Key` header.
- It answers after a small random delay, and makes no faults yet.
- It refuses more than 100 requests per second and channel with 429 and `Retry-After`. Repeated keys count too, refused requests don't.
- A repeated key gets the same answer, but isn't delivered again. The keys are in the database, so they survive a restart.
- Our HTTP client never repeats or redirects a request by itself. Go does both by default, and repeats when there is an `Idempotency-Key`. That would bypass the rate limit.
- The client tells apart: accepted, refused for good (4xx except 429), surely not accepted (429, 5xx, or never connected) and uncertain (timeout or dropped connection).

**7b. Sending**
- A migration adds the sending columns, the final statuses and `channel_limits`.
- Two workers. Each has a separate loop per channel, with up to 20 sends at the same time. At 200 ms per request, 90/s needs about 18.
- The oldest approved messages are sent first. Campaigns approved before this step are sent when the workers first start.
- A slot that is more than 50 ms late is given up, and `maybe_delivered` gets its old value back, because nothing was sent.
- One update checks the lease, consent and address and saves the attempt, so nothing can change between them. The check runs up to 250 ms before the slot, so a slow database doesn't make messages miss it.
- After a 429, 5xx, timeout or dropped connection, the message is tried again after 5 seconds with the same key and no attempt limit. Step 8 replaces this. Other 4xx end the message.
- If the provider was never reached, `maybe_delivered` gets its old value back.
- A normal shutdown finishes the running sends and releases the rest of the batch.

**7c. Dashboard data**
- A list of campaigns, newest first, 20 at a time, with drafts labelled.
- An SSE stream with the send rate and the status counts of the campaigns that are still sending, every second. Finished campaigns never change, so they are only in the list. Each event is complete, so a reconnect needs nothing from before.
- A second stream for a single campaign, which ends when everything is sent.
- The real send time is saved with the result, and the rate is worked out from it. The time of the check is up to 250 ms too early, which showed 113/s at the start of a campaign.
- Open streams end when the API stops. Otherwise each one delays the shutdown by 10 seconds.
- "Sending" and "Finished" are worked out from the messages and never stored, so they can't disagree.
- The rate is per channel and covers all campaigns, because they share the limit.

| Request | Result |
|---|---|
| `GET /api/dashboard?before=` | 20 campaigns, newest first, and `next` for the next page |
| `GET /api/dashboard/events` | Stream: the rate per channel, the limit, the campaigns still sending, and when the last one was approved |
| `GET /api/campaigns/{id}/progress` | Stream: the counts per channel, and at the end the duration and average. 409 with `not_approved` for a draft |

**7d. Pages**
- `/campaigns`, "Dashboard" in the menu: the live number per channel next to its limit, and the campaign list. The start page stays "New campaign".
- Campaigns have no name, so the list shows the start of the brief, with the status, channels, date and progress, such as "1,200 of 3,397 sent".
- `/campaigns/:id` gets the live progress at the top once it is approved, then the duration and the average rate. The example brief is sent in under 3 seconds, so it can be over before anyone looks. The average is only shown if sending took at least a second.
- After approval the marketer stays on the campaign page and sees the sending there.
- The message list loads again when sending ends, and has a "Refresh" button.
- `EventSource` gives up after an error status, so the page has its own retry. Old numbers are marked as outdated.
- Hidden tabs and finished campaigns close their stream, because browsers allow about 6 connections per site.
- Changed in step 9: on a wide screen SMS and email are cards next to each other, and the approval is a bar at the bottom that is always in view. After approval the messages are next to the texts and scroll in their own card. In the rule editor the counts are next to the conditions, and the list of cities opens below its search.

**Final check:** an automated test from brief to sent, then the example brief in the browser.

## Step 8 details
Approved on 2026-12-29. Built in four parts, each reviewed and committed separately, with its tests.

**Done when:** "who" and "that" never hide a description of people, provider faults end in the right status, and the dashboard shows failures, retries, pauses and the consent list. All tests pass without an API key.

**Not in this step:** UI polish, the browser test of the full flow, the real Claude client, and "Refresh dates".

**8a. Audit fixes**
- Finding 1 in `docs/AUDIT.md` (DNS rebinding) is accepted and not fixed. It goes into the README as a limitation.
- After "that", words such as "we", "this" or "they" start the message, as in "Tell all customers that we have new products", so nothing is reported.
- "Who just ordered yesterday" and "who have also ordered last month" are normal conditions. "Who only ordered last month" reports the "only", because a rule can't say it.
- "That" also counts right after a condition, as in "customers in Izmir that write to us".
- A description can go on after an "and" or a comma. There only "… us" and "keep items" are recognised, because "and offer them …" is about the message.

**8b. Faults and retries**
- The last check before a request also looks at the pause, because another worker may already hold claimed messages when it starts. Requests that are less than 250 ms from their slot can still leave.
- A pause can only get longer. Several 429s can arrive together, and a shorter one must not end it early.
- Both limits (5 attempts and 15 minutes) are also checked before sending, because a crash or stopped workers can use them up without a result.
- A 429 doesn't count as an attempt, but the time of the first attempt stays as it is.

**8c. Proof and metrics**
- `/metrics` is on the API and read from the database, so it covers all workers and survives restarts.
- Tests: a crash, several workers with faults on, a pause longer than the lease, and the lease time.

**8d. Dashboard**
- Totals, recent failures with reasons, messages waiting for a retry, paused channels, and the graph.
- The graph counts requests, including failed ones. Counting only successes would show 0 during faults, while 90 requests per second are sent.
- The consent list shows people whose message is still waiting, the last ones in the queue first, because the example brief is sent in about 3 seconds. When nothing is queued, it shows all users. Addresses are masked.
- All of it is in the existing live stream, except the consent list, which loads on its own.
- The consent list loads again when sending starts, but not while somebody uses it.
- Changed in step 9: the consent list is at `/consent`, and the dashboard links to it while something is being sent. Totals, recent failures and the graph as a table are in "Delivery details", which is closed at first. The campaign list shows 10 and scrolls.

| Request | Result |
|---|---|
| `GET /api/dashboard/events` | Also per channel: the rest of a pause, messages by status, requests by result, and the requests and failures of each of the last 60 seconds. And the last 8 failures |
| `GET /api/people` | 10 people whose message is still queued, or all users when there are none |
| `GET /api/people?after=` | 10 of all users, and `next` for the next page. 0 is the start |
| `PUT /api/people/{id}/consent/{channel}` with `{allowed}` | 200 with the person. 404 for an unknown person or channel |

## Step 5 details
Approved on 2026-12-30. Built in four parts, each reviewed and committed separately, with its tests.

**Done when:** copying `.env.example` to `.env` and adding a key makes the app use Claude, a failed call to Claude never stops the flow, and `make eval` shows the expected and actual result of every brief. All tests pass without an API key.

**Not in this step:** editing the audience, saving a brief without a usable rule, and trying Claude again in the background.

**5a. Key protection**
- Built before the real `.env` exists, and tried with a fake key first.
- `.claude/settings.json` is committed and denies `Read(.env)`, `Read(.env.*)` and `Edit(.env)`. `Read(!.env.example)` keeps the example readable.
- These rules don't cover scripts, or commands that print the key without naming the file. A hook also blocks Bash and PowerShell commands that mention `.env`, `docker compose config`, `docker inspect`, and printing a container's environment. It also blocks searches through the whole project, such as `grep -r word .`, because they read `.env` without naming it.
- `.gitignore` also covers `.env.*`, except `.env.example`.
- Remaining risk: a script can still open the file. So the key should be a separate one with a low spending limit, and session exports are searched for `sk-ant-` before committing.

**5b. Claude client**
- `.env.example` gets an empty `ANTHROPIC_API_KEY=`. An empty or blank key means the mock.
- Compose loads the key with `env_file`, which is optional, so the app still starts without `.env`. Only this file counts: a key in the computer's own environment variables is ignored, because it could be billed without anyone noticing. This needs Docker Compose 2.24 or newer.
- Only `api` and the eval get the key. It is read at startup, so a new key needs `docker compose up` again. The startup log says which AI is used. The key itself is never logged.
- Model: Claude Sonnet 5.6 at low effort, because speed matters here. The name is in one place.
- The JSON schema and the prompt are built from the field list in `internal/segment`. A schema can't check number ranges or text lengths, so all our own checks stay.
- The brief goes into the prompt as an escaped JSON string, so it can't imitate our markers.
- With a schema, short texts arrive in one piece. The SMS and the subject appear at once, and the email body streams word by word.

| What happens | Result |
|---|---|
| Server error (5xx, 529) or dropped connection | One retry after about 1 second, then the mock |
| 429 | One retry if `Retry-After` is at most 3 seconds, otherwise the mock |
| Rejected key, no credit, timeout or any other failed call | The mock, without a retry |
| Token limit reached, or the schema wasn't met | Counts as an invalid answer: one more try with the problems |
| Invalid twice | An error, as before. The mock is not used |
| Claude refuses the brief | A clear error. The mock must not take over a brief that Claude refused |
| The browser disconnects | Everything stops. The mock is not used |

- Claude gets 20 of the 30 seconds for the audience and 45 of the 60 for texts, including retries. The mock uses the rest.
- If Claude's first text only has a problem the marketer can fix and the second call fails, the first text is saved, not one from the mock.
- If a call fails while a text streams in, the page clears it and the mock starts again.
- Every new request tries Claude first, so it is used again as soon as it works.
- The page says why the mock was used, such as "Anthropic key rejected, continuing with the mock AI". No credit, busy and not reachable have their own messages. Our code writes them. The log gets the status and request ID.
- The reason is saved with the campaign as one of a fixed list, so it is still there after a reload. If the mock finds no usable rule, nothing is saved and the message is shown with the form.
- The AI that read the brief and the one that wrote the texts are saved and shown separately, because they can differ. If the SMS and the email come from different AIs, the texts are labelled as mock.
- A request that falls back counts once toward the cap.
- Tests use a fake API server: every row of the table, both time limits, a failure in the middle of a stream, an empty key, and that the key is never in a log or an answer.

**5c. Evals**
- The briefs and their expected results are in `evals/`. The user reviews them before the first paid run.
- Every brief goes through the same code and checks as in the app, against its own seeded database.
- Audiences are compared by the people they match, so "at least 3 orders" and "more than 2 orders" are the same. Channels, unsupported parts and the content rules are checked too.
- An unsupported part passes if it holds the expected words and has an accepted reason, because the same part can be quoted in more than one way.
- The fallback is off, because an answer from the mock would count as Claude's. A failed call is shown as an error.
- It passes when every safety brief passes (injection, consent, unclear audience) and at least 90% of the others.
- The report shows brief, expected, actual and result, and also the model, time, tokens and how often a second try was needed. That includes answers that didn't quote the brief exactly.
- `make eval RUNS=3` repeats every brief, because Claude's answers can vary.
- Without a key it uses the mock, and the report is marked "MOCK". `make test` never gets the key.

**5d. Real run**
- Run `make eval` with a key, improve the prompt where it is wrong, and commit the report as evidence. The expected results are only changed after asking.
- Measure how long Claude takes, and check that both time limits fit.
- Propose the updates to README.md and STATUS.md.

**Final check:** the example brief in the browser with Claude, then with a wrong key, then without `.env`.

## Editing the audience: details
Approved on 2026-12-30. This is only the first part, changing the rule of a draft. Built in three parts, each reviewed and committed separately, with its tests.

**Done when:** a draft's conditions can be changed, added and removed on its page, with the new counts visible before saving, and the draft can then be approved. Every approval check works with the edited rule.

**Not in this part:** building an audience by hand when the AI finds none, and "Refresh dates".

**1. Backend**
- `campaigns` gets `rule_edited`, which is true once the marketer changed the rule. The AI's own rule is not kept.
- The campaign response gets `rule` and `rule_edited`.

| Request | Result |
|---|---|
| `PUT /api/campaigns/{id}/rule` with `{version, rule}` | Saves the rule like the other edits. 409 if the draft changed in the meantime or is approved. 422 with the problem for each condition |
| `POST /api/campaigns/{id}/audience` with `{conditions}` | The counts of a rule that isn't saved yet, like `/api/segment/preview` but from the draft's own `as_of`. 409 for an approved campaign |

- Saving never changes `as_of`, so all dates still count from when the brief was submitted. "Yesterday" on a draft that is three days old is the day before the brief.
- Unsupported items and the choices about them stay as they are. We can't know whether an edited rule covers "loyal customers".
- After an edit, the review says "You changed the audience. Check that the texts still fit" if a text will be sent. It doesn't block. It also shows for texts that were written after the edit, and so covers an edit made while the AI was writing.
- The review's message about old dates says that audience edits are not copied to a new draft either.
- Approval needs no new checks, because it reads and validates the stored rule again.

**2. Rule editor as a component**
- `RuleEditor.vue` is taken out of `AudienceView.vue`. It gets the first conditions and a function that counts. `/audience` works as before.

**3. Draft page**
- "Change audience" replaces the counts with the editor, with "Save audience" and "Cancel". The page says who changed the rule.
- The editor can't be opened while the AI writes, and the AI can't be started while it is open.
- Approval is off as long as the editor is open, also without changes. The open editor hides the saved rule, which another tab may have changed. Leaving the page only warns when something was changed.
- The editor says that dates count from when the brief was submitted, and shows that date. The note next to "Edit brief" says that audience changes are not copied to the new draft.
- Unsaved texts are kept when the audience is saved, and the other way round.
- If only something else changed in another tab, the page saves again by itself. If the rule changed, the edit stays on screen and the marketer can load the newest one.
- If the campaign was approved meanwhile, the editor closes and the page says that the edit was not saved.
- After a save, the old counts are never shown as the counts of the new rule.
- "Counted without" becomes "The AI couldn't use", because the edited rule may cover those parts.

## Verification
`make test` runs everything in Docker with no API key:
- **Segment:** invalid and malicious rules rejected; compiled queries return the expected users
- **Dates:** a draft approved days later keeps the same audience, except people who bought in the meantime, and a later purchase never adds anyone
- **Brief:** every example brief gives the expected rule, channels, unsupported items and counts
- **Requests:** changes sent from another website are rejected, and wrong methods return 405
- **Broad audience:** `all users` and near-everyone rules can't be approved without confirmation, also when calling the API directly
- **Channels:** none named → email; SMS named → SMS; both named → both
- **Injection:** malicious mock output (SQL, scripts, extra JSON fields, new links, consent bypass) is blocked or shown as plain text
- **Content:** limits at 160/161 and 80/81 after filling, Turkish characters, emoji, unknown variables, a missing first name
- **Approval:** 20 parallel approvals create one set of messages; stale version returns 409
- **Sending:** several workers with faults on → no duplicate deliveries and never over 100/s, measured by the provider
- **429:** with a pause longer than the lease, no worker sends on that channel until it ends
- **Recovery:** worker killed mid-send, both `Retry-After` formats, and accept-then-drop: followed by a success → `sent` with one delivery, followed by only refusals or the 15-minute limit → `unknown`. Only 5xx → `failed`
- **Consent and address:** withdrawn or changed after approval → not sent and shown as skipped, or as `unknown` after an uncertain send or a crash
- **Frontend:** component tests

`make test-browser` clicks through the full flow in a real browser, also in Docker and with no API key: an example brief, an edited text, a typed confirmation, the approval, one consent withdrawn while messages are being sent, and the end result. Provider faults are off, so every message has a known end. It uses its own containers and database.

`make eval` runs 31 Turkish and English briefs, including injection and unsupported cases. It compares the resulting audience with the expected one and checks content rules. With the mock it only proves the pipeline works; real accuracy needs an API key.

The set also includes the briefs that were hard for the mock, because Claude can make the same mistakes: two groups in one brief, "don't send to …" and other exclusions, a description after the message or in its own sentence ("… about our sale who are rich"), a description without "who" or "that" ("Email customers in Izmir we send offers to", which the mock misses), and a count with a time window before it. Except for the one that the mock misses, they are in `internal/llm/mock_test.go`.

Manual check: fresh clone, no `.env`, `docker compose up`, then run the example brief to the finished dashboard.
