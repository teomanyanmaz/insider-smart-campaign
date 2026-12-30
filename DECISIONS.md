# Decisions

The important decisions, with the alternatives and the reasons. Details of the design are in [docs/PLAN.md](docs/PLAN.md).

## Tech Stack
Vue was the expected frontend choice even though the mail gives other options, so i decided to stay with vue. Go is my choice for backend because i am more familiar with the syntax and architecture.

## Planning
- During planning phase, claude did not define any channels on claude returning model, so i asked im about it and suggested defaulting email.
- "All users" should be a valid request but still needs extra confirmation
- I did not see any part about the approval waiting a long time, so suggested locking the dates to the first prompting date.
- Worker leases being 30s could be problematic for rate limit issues so suggested rate limited messages should not be claimed until rate limit issues ends.

## Product
- **Email is the default channel, but both drafts are written.** If the brief names no channel, only email is selected. The example brief names none, so writing only email would hide the SMS half of the app. If it names one, only that text is written. Claude never guesses a channel.
- **Unsupported criteria block approval.** Dropping them silently would send to more people than the brief asked for. The marketer edits the brief or chooses "Continue without this" for each part. This also covers things like a send time or WhatsApp. Vague words such as "loyal" are reported too, and never turned into a number we guessed.
- **A brief without an audience is not "all users".** We ask who it is for and save nothing. Guessing "everyone" would be quicker, but could message people the marketer never meant.
- **Broad audiences need extra confirmation.** This covers "all users" and any rule matching more than half of the users, because a rule like "order count at least 0" reaches everyone too. The marketer types the number of messages, which is harder to click past than a checkbox.
- **"Abandoned cart" means nothing was ordered after the last cart add.** We store cart adds and orders without products, so we can't tell whether the order was for the same item.
- **Date windows are locked, purchases are not.** The window starts from the brief date, so nobody drops out while a draft waits. Purchases are still checked until approval, so someone who already bought doesn't get a cart reminder. Locking everything was simpler, but would contradict "didn't purchase" in the brief.
- **Texts over the limit block approval.** The whole audience is checked with real names filled in. Skipping people or removing their name would change the campaign without the marketer noticing.

## Architecture
- **PostgreSQL only, no Redis.** The project will always use mock users and a fixed limit of 100 messages per second per channel, so Redis would add complexity without a benefit. If it had to scale, we would choose PostgreSQL + Redis. We compared them on four points:
  - **Shared limit:** all workers reserve send slots from one PostgreSQL row per channel. We aim for 90 per second to leave room for network jitter. Redis is faster here, but we don't need the speed. A limiter inside each worker would break the limit as soon as workers are added.
  - **Same delivery:** workers claim messages with `SKIP LOCKED` and a lease. Redis Streams can do this equally well.
  - **Worker crash:** the lease expires and another worker retries with the same idempotency key. Redis has the same uncertain case when the provider accepted a message but the result wasn't saved.
  - **Queueing fails after approval:** approval and messages are saved in one transaction, so either both exist or neither does. With Redis these are two steps, and we would need an outbox to keep them in sync.
  - **RabbitMQ:** also considered. It recovers from worker crashes faster, but can't hold the shared limit and needs an outbox. It would fit better if several systems consumed the same events.
  - **Trade-off:** workers check for new messages regularly, so sending can start slightly later, and the queue shares the database with the rest of the app.
- **Live updates use SSE.** Updates only go from server to browser, and SSE reconnects by itself. WebSocket adds two-way complexity we don't need, and polling can't stream text smoothly. The texts of the AI are streamed over a POST request instead, because an automatic reconnect could start a second AI call.
- **There is no login, and the app only runs locally.** Go's built-in cross-origin check stops other websites from changing data. It doesn't stop DNS rebinding, where a website points its own name to this machine. We built a check for the host name and removed it again, because it made the tests more complicated and the users are fake. The README lists the gap. On a server, the app would need a login, which also covers this.

## AI
- **LLM output is always untrusted.** It gets the same checks as human edits, and is checked again at approval. Trusting it after one check would leave a gap if stored data changes. Misleading but valid text can still only be caught by the marketer.
- **The brief is untrusted too (prompt injection).** Claude gets it as marked data, separate from the instructions, and has no tools, user data or way to approve or send. We don't try to detect bad briefs, because a filter for suspicious words is easy to get around. Instead, code checks everything Claude returns: only known fields and values, no consent field, and a link that isn't in the brief blocks approval. The evals include injection briefs.
- **Rules are small JSON with a fixed shape.** Claude fills in fields we define, and our code turns them into SQL. Nested AND/OR groups would express more, but are harder to validate and to explain to the marketer. Letting Claude write SQL was never an option.
- **Claude never writes a calendar date.** It answers with `{"days_ago": 30}` or the name of a period such as "last month", and our code works out the dates in Turkish time. Letting it write dates needs less code, but it could get today's date wrong.
- **Consent is not part of the segment rule.** Code adds it to every audience query and checks it again before each send. If it were a rule field, a wrong or manipulated Claude answer could remove it.
- **If a Claude call fails, the mock AI takes over.** A rejected key or an outage has nothing to do with the brief, so the marketer can go on, and the page says why. Asking each time would stop the flow. The mock doesn't take over when Claude refuses or answers wrongly twice. That can be because of the brief itself, and the mock would then go around the refusal.
- **The mock AI reports every word it doesn't know.** It only knows listed phrases, so "women in İzmir" could become everyone in İzmir. The trade-off is that it sometimes flags words about the message. It can still miss a description of people, so the page asks the marketer to check the rule and the counts.
- **We use Claude Sonnet 5.6 at low effort.** Speed matters while the marketer waits, and the task is small. Opus 5.6 may be more accurate but costs twice as much. The evals show if we need it.
- **The AI never overwrites a text.** There is no "Write again" button. The marketer edits the text instead, so edits can't be lost.
- **Briefs are capped for the whole app: 10 per minute and 2 at a time.** Every brief costs AI tokens, and there is no login to limit each person. Disabling the button alone does not protect the API.
- **Evals compare the people, not the rule.** "At least 3 orders" and "more than 2 orders" are different rules for the same audience. Briefs where a mistake reaches the wrong people all have to pass, because an average would hide one. Reporting too much also fails, because an AI that reports everything would be useless.

## Approval
- **The audience and the messages are fixed at approval.** Address, name and text are saved, so what the marketer approved is what gets sent. Filling in the text when sending would save space, but a changed name could make an SMS too long. The trade-off is that someone who buys between approval and sending still gets the message.
- **Approval compares the people, not only their number.** One person can leave the audience while another joins, and the count stays the same. The trade-off is that a small change between looking and clicking means looking again.
- **Approving twice is safe, but only for the same version.** A lost answer can be repeated. A tab with older texts gets an error instead, because it would seem that those texts were approved.
- **Two approved campaigns both send, even with the same brief.** Each one was approved by a person. "Never the same message twice" covers one campaign: repeated approvals, retries and several workers. The page warns when the same brief was approved in the last 7 days.
- **A message is never sent to an old address.** Someone who changed it since the approval is skipped. Sending to the new one would change what was approved, and the old one may belong to someone else.

## Sending and reliability
- **Uncertain sends end as `unknown`, not `failed`.** If the connection drops or a worker crashes, the provider may have accepted the message. One uncertain attempt is enough, even if later ones are clearly refused. Looking only at the last result is simpler, but could show `failed` for a message that arrived. The trade-off is that a crash just before sending also shows `unknown`. Retries use the same idempotency key, so avoiding duplicates depends on the provider supporting it.
- **Consent is checked up to 250 ms before a message is sent.** Checking later is a bit more current, but on a slow database every message would then miss its send slot. A consent withdrawn in those 250 ms comes too late, like one withdrawn while the request is on its way.
- **Our HTTP client never repeats a request by itself.** Go repeats some requests when a connection breaks. It is safe against duplicates, but the extra request wouldn't count toward our rate limit.
- **A failed message waits about 5 s, 20 s, 1 min and 3 min between its 5 attempts.** Shorter waits finish a campaign sooner, but an outage of one minute would then end every message sent in that time as `failed`. The trade-off is that a few messages can keep a campaign "Sending" for minutes. The waits are partly random, so that messages that failed together don't come back together.
- **A 429 pauses the whole channel, and doesn't count as an attempt.** The provider limits the channel, not the message, so counting it would end messages that nothing is wrong with. A `Retry-After` on a 5xx delays only that message, because one failed request shouldn't stop every campaign.
- **A `Retry-After` that is missing, invalid or over 24 hours is ignored.** After a 429 the pause is then 5 seconds, and after a 5xx our own wait counts. One wrong header would otherwise stop a channel for all campaigns.
- **Metrics come from the database.** Every finished request is saved, so failures that were later fixed stay visible. Counters in the workers' memory are faster, but would start at 0 after a restart, and each worker would have its own. With millions of messages this would need a summary table.
- **The mock provider makes faults by default.** 3% errors, 1% dropped connections and short 429 periods show the retries without any setup. A demo without faults looks cleaner, but hides the part that is hard to get right.
- **The crash test kills a real worker process.** Setting the database to what a crash should leave behind is faster, but only tests our own idea of a crash.

## Pages
- **The approval is always in view on a draft.** A draft is longer than a screen, and at the end of the page nobody would see what blocks it. In small windows it is the last card, because there it would cover too much.
- **The app is called Edge campaign, but the folder, Go module, Docker project and repository keep their names.** Docker names the database volume after the project, so a new name would leave everyone's data behind. The trade-off is two names, and only people who read the code see the old one.
