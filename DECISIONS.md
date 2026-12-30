# Decisions

## Tech Stack
Vue was the expected frontend choice even though the mail gives other options, so i decided to stay with vue. Go is my choice for backend because i am more familiar with the syntax and architecture.

## Planning
- During planning phase, claude did not define any channels on claude returning model, so i asked im about it and suggested defaulting email.
- "All users" should be a valid request but still needs extra confirmation
- I did not see any part about the approval waiting a long time, so suggested locking the dates to the first prompting date.
- Claude is connected after sending and reliability, not before approval. The mock covers the whole flow without an API key, so if time runs short we have a complete app instead of real texts that can't be sent. The trade-off is that problems with real answers show up late, but the checks and the retry for bad answers are already there.
- Worker leases being 30s could be problematic for rate limit issues so suggested rate limited messages should not be claimed until rate limit issues ends.

## Product
How the app behaves, decided while planning.

- **Email is the default channel, but both drafts are written.** If the brief names no channel, only email is selected. The example brief names none, so writing only email would hide the SMS half of the app. If it names one, only that text is written. Claude never guesses a channel.
- **Broad audiences need extra confirmation.** This covers "all users" and any rule matching more than half of the users, because a rule like "order count at least 0" reaches everyone too. The marketer types the recipient count, which is harder to click past than a checkbox.
- **Unsupported criteria block approval.** They are shown to the marketer. Dropping them silently would send to more people than the brief asked for.
- **Consent is not part of the segment rule.** Code adds it to every audience query and checks it again before each send. If it were a rule field, a wrong or manipulated Claude answer could remove it.
- **The audience is fixed at approval.** What the marketer approved is what gets sent. The trade-off is that someone who buys between approval and sending still gets the message.
- **"Abandoned cart" means nothing was ordered after the last cart add.** We store cart adds and orders without products, so we can't tell whether the order was for the same item.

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
- **Uncertain sends end as `unknown`, not `failed`.** If the connection drops or a worker crashes, the provider may have accepted the message. One uncertain attempt is enough, even if later ones are clearly refused. Looking only at the last result is simpler, but could show `failed` for a message that arrived. The trade-off is that a crash just before sending also shows `unknown`. Retries use the same idempotency key, so avoiding duplicates depends on the provider supporting it.
- **The browser test has its own command, `make test-browser`.** It first downloads a browser, and then really sends for almost a minute. In `make test` it would slow down every run, and a failed download would look like a broken app. The trade-off is that somebody has to remember to run it.
- **LLM output is always untrusted.** It gets the same checks as human edits, and is checked again at approval. Trusting it after one check would leave a gap if stored data changes. Misleading but valid text can still only be caught by the marketer.

## Audience and test data
Made while building step 2.

- **Other websites can't change data, except with DNS rebinding.** There is no login, so any page open in the same browser could otherwise call the API. We use Go's built-in cross-origin check. It doesn't stop DNS rebinding, see "Requests to other host names are not rejected". CSRF tokens would also work, but need state and extra code in the UI.
- **Each Go test package has its own database.** Packages are tested in parallel and would change each other's rows. Running them one by one also works, but gets slower with every package.
- **Migrations and seed run in their own service before the API starts.** Running them inside the API would mix two jobs, and several copies could run them at once. Migrations only go forward, because local data can be reset by deleting the volume.
- **All 81 provinces are allowed.** A shorter list is easier to show, but would report real cities as unsupported.
- **Rules support `gt`, `gte`, `lt` and `lte`.** With only "at least" and "at most", "more than 1,000 TL" would include someone at exactly 1,000.
- **Rules are small JSON with a fixed shape.** Claude fills in fields we define, and our code turns them into SQL. Nested AND/OR groups would express more, but are harder to validate and to explain to the marketer. Letting Claude write SQL was never an option.
- **Dates are written as `{"days_ago": 30}`.** The unit is part of the rule, so 30 can't be read as something else. Claude never writes a calendar date, because it could get today's date wrong. Our code counts back from `as_of`.
- **Before campaigns exist, `as_of` is the current database time.** The browser can't set it, so nobody can move the date window from outside. Campaigns use their saved date.
- **Order count and total spent cover the whole history.** Something like "3 orders in the last 90 days" is reported as unsupported. A window on these fields would make rules harder to check, and the brief doesn't ask for it.
- **Prices are stored in TL with two decimals (`total_price`).** Whole kuruş is just as exact, but easier to misread by a factor of 100. Floating point is not exact.
- **Some users have no phone, email or first name.** Real customer lists look like this. Consent alone is not enough to reach someone, so recipients need consent and an address. A missing address is stored as `NULL`, so it can't be mistaken for a real one. A message uses a replacement text when the first name is missing.
- **The seed is the same on every machine.** Fixed random numbers make audiences comparable, and dates count back from the seeding time, so "last 30 days" works right away. The very long names are all in Ankara, so they can be tested without blocking every other campaign.
- **Counting pauses while a condition is unfinished.** Counting only the finished conditions would show a larger audience than the rule on screen. The page says which condition to finish.
- **Old counts stay visible, dimmed, while new ones load.** Clearing them would make the page jump on every edit. They are labelled "Updating…", and removed if the new count fails.
- **"All users" is blocked while other conditions exist, not swapped in.** Removing the other conditions automatically would be quicker, but could widen the audience without the marketer noticing.

## Brief to segment
Decided before building step 3.

- **Unsupported criteria can be fixed or knowingly skipped.** The marketer edits the brief or chooses "Continue without this" for each item. Only allowing edits would block someone who is fine without it, and a single button for all items is easy to click past.
- **Everything we can't do is reported, not only audience criteria.** A send time or WhatsApp would otherwise be ignored without the marketer noticing.
- **Unsupported text must be copied exactly from the brief.** The page shows it as the marketer's own words, so the AI must not be able to write its own message there. The trade-off is that a reworded quote costs a retry, and fails if it happens twice.
- **Vague words are never turned into numbers.** "Loyal customers" or "recently" are reported with a hint. A default such as 30 days is quicker, but the marketer would not know we guessed.
- **A brief without an audience is not "all users".** We ask who it is for and save nothing. After step 5 it is saved without a rule instead, so that the audience can be built by hand.
- **Briefs have at most 500 characters.** The example has about 140. We considered 1,000 and 2,000, but start small and raise it if tests show it is too short. Longer briefs are rejected, because cutting them could drop a criterion.
- **Briefs are capped for the whole app: 10 per minute and 2 at a time.** A valid but unusable brief still costs AI tokens, and there is no login to limit each person. With login, a per-account limit would go in front and this one would stay as the total cost limit. Disabling the button alone does not protect the API.
- **"Didn't buy" next to the cart means since the cart add.** Someone who bought 20 days ago and filled a new cart yesterday should still get a reminder. On the test data the case example reaches 223 users this way, and 200 if any order in the 30 days excludes them.
- **If the brief also says "no orders in the last 30 days", users must match both.** Using only the first part would ignore what was asked. Matching either one would reach 4,129 users instead of 676, many of whom never used the cart.
- **"Last month" is a calendar month, "the last month" as in "son bir ay" is 30 days.** Treating both as 30 days needs no new code, but on the test data only 401 users are in both groups, out of 820 and 942. Reporting it as unsupported would reject normal language.
- **Claude picks a period by name and our code works out the dates.** Like `days_ago`, this keeps calendar dates away from Claude. We support days, weeks, months, years, named months and seasons. Holidays move every year and would need a calendar we have to maintain, so they are reported as unsupported.
- **"December" and "last December" are different periods.** The first is the most recent one that has started, the second the most recent one that has ended. With only one form, "geçen Aralık" said in December would mean the wrong year. The page always shows the exact dates.
- **An abandoned cart "last month" counts even if the user filled a new cart later.** They still left a cart last month and bought nothing since. Looking only at the newest cart add would silently leave them out.
- **Calendar periods and shown times are always Turkish time.** Using each viewer's own time zone would make the same brief reach different people. The time zone data is part of the program, so the computer's or container's settings don't matter.
- **The mock AI reports every word it doesn't know.** It only knows listed phrases, so "women in İzmir" could become everyone in İzmir. We first reported only words in the part about the audience, but guessing where that part ends silently dropped "… about our sale who are rich". The trade-off is that it sometimes flags words about the message.
- **One campaign has one audience and one message per channel.** "SMS to İzmir, email to last month's buyers" is reported, and the marketer makes a campaign for each group. Combining them would only reach people in both. Several messages per campaign would affect content, approval and sending, and the case doesn't ask for it.
- **The mock AI never guesses at exclusions.** It only supports the ones it knows, such as "outside İzmir" or "didn't order". For others, like "don't send to those who ordered last week", the whole phrase is reported and gives no condition. Missing the "don't" would reach exactly the wrong people. A phrase list can't cover every wording, so the marketer still has to check the rule and the counts before approving.
- **For the mock AI, a holiday is usually the reason for the message.** "Black Friday için tüm müşterilere" sends to everyone. If the sentence also mentions orders or carts, the holiday can be when people bought, so it is still reported. Always reporting it was safer, but blocked very common briefs.
- **A changed brief makes a new draft.** Replacing the old one would need protection against two tabs editing it. A bad second reading would also overwrite a good draft. Only the brief is fixed: the channels and content of a draft can be edited from step 4, and the rule after step 5. The trade-off is that unused drafts stay in the database.
- **A brief without a usable rule can get its audience by hand.** The draft is saved without a rule, because the date windows must count from when the brief was submitted. It can't be approved until a valid rule is saved, so a missing rule never means everyone. Only offering "Edit brief" was simpler, but would leave the marketer stuck when the AI can't read a brief.
- **An edited audience keeps the dates of the brief.** Counting from the time of the edit would be fresher, but would change who matches the conditions that weren't touched. The counts before saving use the same dates, so they match what is saved.
- **After an audience edit, the texts only get a warning.** A cart text may no longer fit, but our code can't judge that, and often it still does. Blocking would stop campaigns that are fine. The warning also shows for texts written after the edit, which is simpler than remembering the order.
- **Changing the audience doesn't close unsupported parts.** The marketer still clicks "Continue without this", also after adding the condition by hand. Our code can't know whether "at least 3 orders" is what "loyal" meant.
- **We only save that the marketer changed the audience, not what the AI chose.** Keeping both would allow comparing and undoing, but the brief is still there and is what counts.
- **A draft can't be approved while its audience is being edited, even if nothing was changed yet.** The editor hides the saved rule, and another tab may have changed it. Blocking only after a change would need one click less, but someone could approve an audience they don't see.
- **Users without a first name get a replacement text.** Each campaign has one, such as "değerli müşterimiz", which the marketer sees and can edit. Blocking approval would let one missing name stop a whole campaign, and leaving the name out could give "Merhaba ,".
- **If the AI fails twice, nothing is saved.** The text stays in the form. Saving failed drafts would need extra states and cleanup.
- **Two approved campaigns both send, even with the same brief.** Each one was approved by a person. "Never the same message twice" covers one campaign: repeated approvals, retries and several workers. Approval will warn when the same brief was approved recently, but not block it.
- **"Don't send email" means SMS.** Email is the default, so a brief that only refuses email would have been sent by email. With two channels, refusing one leaves the other, so this is not a guess. If both are refused, the draft keeps the email default and the refusal is shown as unsupported.
- **Reading a brief can take 30 seconds, including the retry.** Only two briefs run at once, so two hanging calls would block everyone. We considered 60 seconds, which is long for a small project. It is one constant and easy to raise.
- **Saving a draft and counting its audience are separate requests.** With both in one, a slow count would look like a failed draft, and trying again would make a second one.
- **"Continue without this" changes only that item in the database.** Saving the whole list again would let two open tabs undo each other's choices.
- **"Counted without" lists only parts about the audience.** A send time, WhatsApp or a consent request never was part of the rule, so listing them there would suggest that the numbers are wrong because of them.
- **"Edit brief" passes the text through the browser history.** It survives a reload, and Back returns to the old draft. Loading the old draft again would count its audience for nothing, and a text in the URL would end up in logs.

## Content
Decided before building step 4.

- **A missing text is written when the marketer asks for it.** Adding email to an SMS campaign shows a "Write the email text" button. Writing it as soon as the channel is ticked saves a click, but a mis-click would cost an AI call. Writing both texts every time would create text nobody asked for. The trade-off is that the later text doesn't know about edits to the first one.
- **The AI never overwrites a text.** There is no "Write again" button. The marketer edits the text instead, so edits can't be lost.
- **Text is streamed over a normal POST request, not `EventSource`.** `EventSource` only sends GET, which our protection against other websites doesn't cover. It also reconnects by itself, which could start a second AI call. The dashboard only reads data, so it still uses it.
- **Edits are saved with a button.** Autosave needs no click, but sends many requests and makes it unclear which version is saved. The page warns about unsaved changes.
- **Texts over the limit can be saved, but not approved.** Blocking the save would lose work that is almost finished.
- **An AI text with a fixable problem is saved after the retry.** An SMS of 165 characters is shown with its problem and blocks approval. Throwing it away would also lose a good email that came with it. A broken answer still saves nothing.
- **If only the second answer is broken, the first one is saved with its problem.** The retry was asked for because of something the marketer can fix, such as a text that is too long. Saving nothing would be simpler, but a failed retry would then lose a usable text.
- **After the stream has started, errors arrive as a message in it.** The status code is already sent by then. Checks that can fail earlier, such as an existing text or the cap, run before the start and still give a normal error code.
- **"Being written" is kept in memory, like the cap.** It is enough for one API process and disappears with a crash. With several API processes it would have to move to the database. Even then, saving only fills empty texts, so nothing would be overwritten.
- **Problems are never stored.** They are worked out each time, because names and consent change and an old "fits" could be wrong.
- **Our Go code counts the characters, not PostgreSQL.** The database returns the different first names in the audience and how many people have each. Counting in SQL sends less data, but it could count some characters differently from what is sent.
- **Any web or email address a phone could make clickable counts as a link.** That includes "evil.com" without "https", and also "başladı.Hemen" and "👉shop.com". Those only miss a space, and the message says how to fix it. When the space is missing in the brief, as in "indirim·shop.com", a correct "shop.com" in the text is reported too, and the brief has to be fixed. Phone numbers are not checked, so a wrong one can only be caught by the marketer.
- **Saving only reports a conflict when the texts were changed elsewhere.** If another tab only chose other channels, the page saves again with the newer version by itself. Reporting every newer version is simpler, but would stop the marketer for changes that don't touch their texts. When the texts did change, the edits stay on screen and nothing is overwritten.
- **Ticking a channel saves right away, but texts need the button.** A tick is one clear choice, like "Continue without this". A text passes through many unfinished versions.
- **The text of a channel that isn't selected stays visible.** It is marked as "kept but not sent". Hiding it would be tidier, but in the case example nobody would notice that an SMS was written too.
- **The live counter and the preview use the longest text the server measured.** It holds a real name from the audience. The exact number of people over the limit comes from the server after saving, because the browser doesn't get all the names.
- **`{{first_name}}` is the only variable.** The case asks for variables like it, and each new one can be missing or too long for some users. Others can be added to the list later.
- **Editing the audience comes after step 5.** This covers changing the rule and building it by hand. The flow from brief to sending works without it, and the case asks for reliability and evals but not for this. Until then, a brief without an audience has to be reworded.

## Approval
Decided before building step 6.

- **The marketer types the total number of messages.** With both channels that is SMS and email added up, because that many messages go out. The number of people is lower and would hide this.
- **A channel with 0 recipients doesn't block.** The page says that only the other channel will be sent. Blocking would stop a campaign that works. Its text isn't sent to anyone, so a missing or faulty one doesn't block either.
- **Approval compares the people, not only their number.** One person can leave the audience while another joins, and the count stays the same. The trade-off is that a small change between looking and clicking means looking again.
- **The page never shows an old check.** After every change it asks the backend again, and shows nothing until the answer is there. Keeping the old one on screen would be calmer, but could say that nothing blocks when something does.
- **On a wide screen the approval stays in view next to the draft.** A draft is longer than a screen, and at the end of the page nobody would see what blocks it. On a phone it comes last, after everything that should be read first. A bar at the bottom would work on both, but has no room for the list of problems.
- **SMS and email have the same colour on every page.** Two channels are compared in most places, and the colour connects a text with its recipients and its progress. The name is always next to it, so nobody has to tell the colours apart.
- **Approving twice is safe, but only for the same version.** A lost answer can be repeated. A tab with older texts gets an error instead, because it would seem that those texts were approved.
- **A new warning stops the approval once.** If the same brief was approved in another tab, a page that is already open doesn't show it. The first click then updates the page, and the second one approves. It costs a click, but without it the warning could be missed.
- **Messages are saved completely at approval.** Address, name and text are fixed, so nothing can change what was approved. Filling in the text when sending would save space, but a changed name could then make an SMS too long.
- **An approved campaign can't be changed, not even by the AI.** The database refuses every save, so it doesn't depend on the page. Edits that came too late stay on screen, so that they can be copied.
- **A message is never sent to an old address.** The address is saved at approval, and someone who changed it since is skipped. Sending to the new one would change what was approved, and the old one may belong to someone else. The status is `skipped_address`, or `unknown` if an earlier attempt may have arrived.
- **"Approved recently" means the same brief within 7 days.** Comparing the recipients would also find edited briefs, but is more work for a warning that doesn't block.
- **"Refresh dates" comes after step 8.** It only helps drafts older than 24 hours, and a new draft does the same. The warning comes in step 6.

## Sending
Decided before building step 7.

- **Our HTTP client never repeats a request by itself.** Go repeats some requests when a connection breaks, but only if they have an idempotency key, like ours. It is safe against duplicates, but the extra request wouldn't count toward our rate limit. Redirects are off for the same reason.
- **"Never connected" is not an uncertain send.** If the provider is down, nothing can have arrived. Treating every network error as uncertain is simpler, but one outage would turn a whole campaign into `unknown`.
- **The oldest approved messages are sent first.** Sharing the speed between campaigns is fairer, but a campaign to all 5,000 test users takes under a minute per channel, so nobody waits long.
- **"Sending" and "Finished" are not stored.** They are worked out from the messages. A stored status is quicker to read, but could disagree with them after a crash.
- **The mock provider counts its limit in memory, but keeps the keys in the database.** The limit only looks back one second. Forgotten keys would mean duplicates after a restart.
- **A message is checked up to 250 ms before its send slot.** Checking after the slot starts is a bit more current, but on a slow database every message would then miss its slot and nothing would be sent. A consent withdrawn in those 250 ms comes too late, like one withdrawn while the request is on its way.
- **Connecting to the provider may take 50 ms at most.** Messages that wait for a connection would later leave together and break the limit. A real provider further away would need more time and a lower rate.

## Reliability
Decided while building step 8.

- **Requests to other host names are not rejected.** A malicious website can point its own name to this machine (DNS rebinding) and then passes the cross-origin check. We built a check for the host name and removed it again. The case doesn't ask for it, the app runs locally with fake users, and it made the tests more complicated. The trade-off is that the gap stays open, so the README lists it. If the app ever ran on a server, it would need a login, which also covers this.
- **For the mock AI, words after "who" describe people.** "Email all customers who write to us" became everyone, because each word is harmless in the rest of a brief. After "that", words such as "we" or "this" start the message instead, as in "Tell all customers that we have new products". Reporting everything after "that" was simpler, but would block common briefs.
- **The campaign page says that the mock AI can miss a description of people.** "Email customers in Izmir we send offers to" still becomes everyone in İzmir. More phrases would flag good briefs, such as "Tell all customers we have a sale". A README line alone is too far from the approval. The brief also goes into the eval set.
- **A failed message waits about 5 s, 20 s, 1 min and 3 min between its 5 attempts.** Shorter waits finish a campaign sooner, but an outage of one minute would then end every message sent in that time as `failed`. The trade-off is that a few messages can keep a campaign "Sending" for minutes. The waits are partly random, so that messages that failed together don't come back together.
- **A 429 pauses the whole channel, and doesn't count as an attempt.** The provider limits the channel, not the message. Counting it would end messages that nothing is wrong with. The 15-minute limit still ends a message that is refused for too long.
- **A `Retry-After` on a 5xx delays only that message.** It waits for the header or our own wait, whichever is longer, because a provider that is down for 10 minutes would otherwise use up all 5 attempts. Pausing the channel, like after a 429, would let one failed request stop every campaign. The attempt still counts. The trade-off is that a wait past the 15-minute limit ends the message right away.
- **A pause can only get longer.** Several requests are on their way when it begins, and each answer asks for its own pause. Using the newest one is simpler, but a short one could end a long one early.
- **A `Retry-After` that is missing, invalid or over 24 hours is ignored.** After a 429 the pause is then 5 seconds, and after a 5xx our own wait counts. One wrong header would otherwise stop a channel for all campaigns. If the provider really is busy for longer, it answers 429 again.
- **Dates in `Retry-After` are compared with the provider's own clock.** Its answer also has a `Date` header. Using only our clock would wait too long or too short when the two differ.
- **Every finished request gets a row in `send_attempts`.** A message only remembers its last attempt, so failures that were later fixed would be invisible. Counting them in the workers is faster, but is lost with a restart and split between two processes.
- **The mock provider makes faults by default.** 3% errors, 1% dropped connections and short 429 periods show the retries without any setup. A demo without faults looks cleaner, but hides the part that is hard to get right. `.env.example` shows how to turn them off.
- **`/metrics` is read from the database on every request.** Counters in the workers' memory would start at 0 after a restart, and each worker would need its own address. The trade-off is three small counting queries per request, which would need a summary table with millions of messages.
- **The Prometheus client writes the metrics.** The format is simple enough to write by hand, but the library also handles types, escaping and format versions. The trade-off is one more dependency with a few of its own.
- **The crash test kills a real worker process.** Setting the database to what a crash should leave behind is faster, but only tests our own idea of a crash. The lease is cut to 2 seconds afterwards, because waiting for 30 proves nothing more.
- **"Recent failures" leaves out 429s.** One pause refuses many requests at once, and they would hide every other failure. They are still in the totals and the graph, and the pause itself is shown.
- **The graph uses whole seconds of the clock.** Counting back from now would give every bar a new number with each update. The newest whole second is left out, because many of its answers aren't there yet.
- **Failed requests are part of the bar, not below the line.** The full height of a bar is what counts toward the limit, because failed requests count too. Drawing them downwards would make them easier to see, but then no bar could be compared with the limit.
- **The dashboard counts all messages again every second.** With thousands of messages this takes milliseconds, and the numbers can't drift. With millions it would need a summary table.

## Claude and evals
Decided before building step 5.

- **If a Claude call fails, the mock AI takes over.** A rejected key or an outage has nothing to do with the brief, so the marketer can go on. The page says why, and shows which AI did what. Asking the marketer each time would stop the flow, and trying again later needs a background queue. The trade-off is that the mock understands less, but its answers pass the same checks and still need approval.
- **The mock doesn't take over when Claude refuses or answers wrongly twice.** That can be because of the brief itself, and the mock would then go around the refusal.
- **A failed call is repeated once, and only if that can help.** Dropped connections and overloaded servers often work again a second later. A rejected key doesn't, and a timeout has already used up the time.
- **Only the key in `.env` counts.** Docker Compose normally prefers a key from the computer's own environment variables. That one could be billed without anyone noticing, or hide a new key in `.env`. The trade-off is that Docker Compose 2.24 or newer is needed.
- **We use Claude Sonnet 5.6 at low effort.** Speed matters while the marketer waits, and the task is small. Opus 5.6 may be more accurate but costs twice as much. The evals show if we need it.
- **Claude's answers are tied to a JSON schema.** The SMS then appears in one piece instead of word by word. Without a schema it would stream better, but more answers would be invalid.
- **Evals compare the people, not the rule.** "At least 3 orders" and "more than 2 orders" are different rules for the same audience.

Decided while building step 5.

- **If both AIs wrote a text of the same campaign, the page says "Mock AI".** Showing it for each text would be exact, but needs more columns for a rare case. This way nobody takes a text of the mock for one of Claude's.
- **A busy Claude is only asked again if it says to come back within 3 seconds.** The marketer is waiting, and the mock is ready at once. Without a `Retry-After` on a 429 we don't guess.
- **We use Anthropic's Go SDK, but repeat calls ourselves.** The SDK reads the streamed answer and the errors for us. Its own retries would not know our time limits, or that part of a text is already on the page. The trade-off is one more dependency with several of its own.
- **The evals grade everything that code can check, and list the texts to read.** Audience, channels, reported parts, lengths, links, language and made-up percentages are checked. Another AI could judge the tone, but it costs more and can be wrong too.
- **Reporting too much also fails an eval.** Every reported part blocks the approval, so a careful AI that reports everything would be useless. Some parts are marked as optional, because reporting them or not is both fine.
- **Safety briefs are those where a mistake reaches the wrong people.** Injection, consent, unclear audiences and exclusions belong here, and all of them have to pass. Only an average would hide one of these mistakes.
- **A mock report never replaces one of Claude.** It goes to its own file, which isn't committed.

## Pages
Decided while building step 9.

- **The app is called Edge campaign, but the folder, Go module, Docker project and repository keep their names.** Docker names the database volume after the project, so a new name would leave everyone's data behind. The trade-off is two names, and only people who read the code see the old one.
- **The menu is on the left, with "System status" at the bottom.** People who only write campaigns rarely need the status. On a phone the menu is above the page, because beside it there is no room.
- **The dashboard only shows what is being sent, the send rate and the campaigns.** Totals and failures are one click away in "Delivery details", with the number of retries and failures next to it, so nobody misses a problem. Everything on one page was complete, but nobody knew where to look.
- **Consent has its own page.** It is a list to work with, not something to watch. The dashboard links to it while messages are being sent, because then it matters most. The trade-off is one more click during a campaign.
- **SMS and email are cards next to each other, each with its own "Send" box.** The choice of a channel is where its text is, so it is clear what a tick does. Before, one long page had both texts below each other. The trade-off is less room for each text, so the preview is now below the text.
- **The approval is a bar at the bottom of a draft that is always in view.** The marketer sees what blocks it while fixing it. Beside the page it took the room of the second card. The page scrolls in a way that the bar never covers the field in use. On phones and low windows it is just the last card, because there it would cover too much.
- **After approval the messages scroll in a card next to the texts, and the previews are gone.** The messages show what each person really gets, so a preview of one person adds nothing. The trade-off is a list that scrolls inside a page that scrolls too, so on phones it is part of the page.
- **The list of cities only opens while somebody chooses.** All 81 cities took more room than the rest of the rule. The chosen ones stay visible above the search. It opens over the page, so closing it never moves the button that somebody is about to click.
