# 2. HTTP interactions on serverless hosting

Status: Accepted. Implemented: the signed endpoint, the two cron schedules, reminders and the health check.

## Decision

- Run on Vercel Hobby, with Postgres on Neon. Past: the bot was first written as TypeScript functions. It is now Go, behind a relay in the web app.
- Receive Discord's HTTP interactions only. Open no gateway connection.
- Check the Ed25519 signature on the raw body before anything else, and refuse timestamps more than 5 minutes off. Answer only servers in `ALLOWED_GUILD_IDS`.
- Run the daily job from two cron schedules on one path, protected by `CRON_SECRET`. The second only recovers a failed first run. [The runbook](../RUNBOOK.md#when-it-runs) gives the times.
- Claim a reminder, send it, then mark it sent. A later run may take over a claim older than 2 minutes, twice the function's time limit. If several reminders are due for a task, send only the most urgent.

## Why

The bot has to cost $0 a month and serves one club. A gateway bot needs a process that runs all day, which free serverless hosting does not offer. Reminders need only daily precision.

## Consequences

- **The bot sees only what it is sent.** It gets no message content, reactions, joins, leaves, role changes, or channel and thread events. A deleted forum goes unnoticed until the next health check or failed send. A member who left may stay assigned to tasks.
- Discord needs a first reply within 3 seconds. Slow work is finished afterwards, with a token that lasts 15 minutes. The web app keeps the request alive with Next's `after()`.
- Reminders arrive within an hour, not at a set time. Vercel does not retry, so the second schedule is the only retry.
- Nothing inside a cron can report that it did not run. Someone has to check `job_runs`.
- A crash between sending and marking can send a reminder twice. That is better than missing a deadline.
- A flood of requests can use up Hobby's limits and take the bot offline, in most cases for 30 days. It costs no money.
- Hobby is for non-commercial personal use. Vercel's docs do not say whether a student organisation's bot counts, so ask Vercel Support if in doubt.
- Neon stops an idle database, and the next query waits for it to start. Check 19 of [STAGING_CHECKLIST.md](../STAGING_CHECKLIST.md) tests whether that fits in Discord's 3 seconds.
- A gateway connection would need always-on hosting, which may not be free.
