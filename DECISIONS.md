# Decisions

## Tech Stack
Vue was the expected frontend choice even though the mail gives other options, so i decided to stay with vue. Go is my choice for backend because i am more familiar with the syntax and architecture.

## Planning
- During planning phase, claude did not define any channels on claude returning model, so i asked im about it and suggested defaulting email.
- "All users" should be a valid request but still needs extra confirmation
- I did not see any part about the approval waiting a long time, so suggested locking the dates to the first prompting date.
- Worker leases being 30s could be problematic for rate limit issues so suggested rate limited messages should not be claimed until rate limit issues ends.

## Architecture
Design choices, written before implementation.

- **PostgreSQL only, no Redis.** The project will always use mock users and a fixed limit of 100 messages per second per channel, so Redis would add complexity without a benefit. If it had to scale, we would choose PostgreSQL + Redis. We compared them on four points:
  - **Shared limit:** all workers reserve send slots from one PostgreSQL row per channel. We aim for 90 per second to leave room for network jitter. Redis is faster here, but we don't need the speed. A limiter inside each worker would break the limit as soon as workers are added.
  - **Same delivery:** workers claim messages with `SKIP LOCKED` and a lease. Redis Streams can do this equally well.
  - **Worker crash:** the lease expires and another worker retries with the same idempotency key. Redis has the same uncertain case when the provider accepted a message but the result wasn't saved.
  - **Queueing fails after approval:** approval and messages are saved in one transaction, so either both exist or neither does. With Redis these are two steps, and we would need an outbox to keep them in sync.
  - **RabbitMQ:** also considered. It recovers from worker crashes faster, but can't hold the shared limit and needs an outbox. It would fit better if several systems consumed the same events.
  - **Trade-off:** workers check for new messages regularly, so sending can start slightly later, and the queue shares the database with the rest of the app.
- **Date windows are locked, purchases are not.** This refines the locked dates choice above. The window starts from the brief date, so nobody drops out while a draft waits. Purchases are still checked until approval, so someone who already bought doesn't get a cart reminder. Locking everything was simpler, but would contradict "didn't purchase" in the brief.
- **Live updates use SSE.** Updates only go from server to browser, and SSE reconnects by itself. WebSocket adds two-way complexity we don't need, and polling can't stream text smoothly.
- **Over-limit messages block approval.** The whole audience is checked with real names filled in. Skipping people or removing their name would change the campaign without the marketer noticing.
- **Uncertain sends end as `unknown`, not `failed`.** If the connection drops, the provider may have accepted the message. Retries use the same idempotency key, so avoiding duplicates depends on the provider supporting it.
- **LLM output is always untrusted.** It gets the same checks as human edits, and is checked again at approval. Trusting it after one check would leave a gap if stored data changes. Misleading but valid text can still only be caught by the marketer.
