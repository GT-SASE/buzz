# Runbook

What to do when something is wrong with the bot, and how to release a change to its database.

- For a leaked secret, read [SECURITY.md](SECURITY.md#if-a-secret-leaks).
- To get data back, read [RECOVERY.md](RECOVERY.md).

Unless a section says otherwise, the SQL here only reads. Run it as the owner, in Neon's SQL editor or `psql`. What this page says about failures comes from the code and from tests with a stand-in for Discord, not from real failures.

## When it runs

| Run | Time | What it does |
| --- | --- | --- |
| Morning | 15:00 UTC: 10 AM Eastern in winter, 11 AM in summer | Sends task reminders, then event reminders, then checks the forums |
| Recovery | 17:00 UTC | Nothing after a good morning run. After a failed one, it carries on |

- Each run can start at any point in its hour.
- **An outage, a rate limit or a refused token** stops the run, and the recovery run carries on. If both runs of a day stop, the task reminders still due go out the next day, the most urgent one for each task. That day's event reminders are lost.
- **A locked post, or one the bot cannot open,** makes every run fail until someone fixes the post or closes the event. The logs say `Thread refused the bot for event <id>`. Other events' reminders still go out.

## Where to look

**Check this once a week. Nothing alerts you when reminders stop or fail.** The table `job_runs` is the record to trust:

```sql
SELECT started_at, status, error, results
FROM discord_bot.job_runs
WHERE job_name = 'reminders'
ORDER BY started_at DESC
LIMIT 7;
```

You should see a recent `succeeded` row for each day. A quiet day has no `messages_sent`, because a count of zero is left out.

| In `results` | Meaning |
| --- | --- |
| `channels_inaccessible` | A post or forum refused the bot. Check whether the post is locked, and give the bot its three permissions on the forum again, as in [SETUP.md](SETUP.md#7-invite-the-bot-and-register-commands) |
| `deferred_halted` | Reminders left when a run stopped. The next run takes those still due |
| `deferred_cap` | Reminders left because the run reached its limit of 100 messages |
| `threads_missing`, `events_stopped` | An event's post is gone, so its reminders stopped. Run `/event link` in a new post |
| `event_...` | The same counts for event reminders, and one `event_<kind>_sent` for each kind |
| `event_render_failed` | An event reminder could not be written. The logs name the event |
| `event_items_refused` | Discord refused the text. The reminder is recorded as `skipped` and not sent again |
| `stale_truncated`, `event_stale_truncated` | More than 500 unfinished reminders. The recovery run carries on |

Two other places:

- **The `health_check` rows in `job_runs`.** They copy `deferred_cap`, `threads_missing` and `events_stopped` as `reminders_<name>`, and the logs say `Latest reminder run needs a look`. They record `reminders_stale` when the last good run is over 26 hours old. The same cron writes them, so they cannot report a cron that stopped.
- **Vercel's logs.** They hold fixed text, IDs and error codes, for one hour on Hobby. A cron call answers 200 if the day's jobs succeeded and 500 if not. Vercel does not alert on a 500.

## Event reminders

[The README](README.md#what-it-does) says which go out when. To see what went out for one event:

```sql
SELECT kind, reminder_date, state, attempts, claimed_at, sent_at
FROM discord_bot.event_reminder_log
WHERE event_id = '<event-id>'
ORDER BY reminder_date, kind;
```

| Day | `kind` |
| --- | --- |
| E−35 | `steps_unassigned` |
| E−28 | `budget_due`, `engage_due` |
| E−21 | `budget_overdue`, `engage_overdue` |
| 7 days after Engage post is done, even after the event | `engage_picture_late` |
| E−7 | `marketing_week`, `slides_unassigned`, `pickup_unset` |
| Saturday before | `marketing_saturday` |
| E−2 | `slides_due`, `pickup_before` |
| E−1 | `slides_tomorrow` |
| E | `event_today`, `pickup_day` |

`daily_steps` appears only in old rows.

**How a reminder is recorded.** A run marks it `claimed`, sends it, then marks it `sent`. A claim over 2 minutes old was left by a run that died. A later run sends it if it is still due, or marks it `skipped` if it can never go out. It leaves the claim alone while the forum is not managed or the server's reminders are off.

**Which day a run counts as.** Both runs of a day use the server's local date at 15:00 UTC. A run you start by hand before 15:00 UTC counts as the day before.

## The bot was removed from a server, or the server was deleted

Discord does not tell the bot. It finds out the next time it sends or checks a forum. Nobody has confirmed which of these two answers Discord gives:

| Discord's answer | What you see |
| --- | --- |
| 50001 or 10004 | Every run fails with `channels_inaccessible` and sends nothing. Unsent reminders wait, and task reminders still due go out once the bot can post again |
| 10003, for the post and its forum | The run succeeds. The forum is marked `unavailable`, `channels_gone` is counted, and its events stop. A deleted forum does this too |

**If the bot was removed by mistake:**

1. Invite it again with `permissions=0`, as in [SETUP.md](SETUP.md#7-invite-the-bot-and-register-commands).
2. Check each forum, and grant the three permissions again. Discord may not have kept them.
3. Register the commands again: `go run ./cmd/buzzctl discord register <guild-id>` from `sites/backend`, as in the same step of SETUP.md.
4. Run `/config`. If a forum shows as marked deleted but listed by Discord, add it again. This also redraws its 10 most recently changed posts.
5. Check that the next `reminders` row says `succeeded`.

**If the server is gone for good:**

1. Take its ID out of `ALLOWED_GUILD_IDS` in Vercel and redeploy. Runs then skip it and count `guilds_not_allowed`.
2. The setting cannot be empty, or every run fails. If this was the only server, leave the ID in and accept the failing job until there is a new one.
3. The server's data stays. See [Member data retention](#member-data-retention).

## A full database

Check the size on the project's usage page in the Neon console. `discord_bot.row_versions`, `job_runs` and the reminder logs only grow.

**Do not delete rows by hand.** If the database is near the plan's limit, take a [manual export](RECOVERY.md#a-manual-export) and move to a paid plan. That is the owner's decision.

## Commands fail

| What members see | Cause and fix |
| --- | --- |
| "Something went wrong. Nothing else was changed. Please try again in a moment." | Go is down, too slow or answered wrongly. Nothing was tried twice. Read the Go logs |
| "Something went wrong and this may or may not have been saved. Check before trying again." | The work failed after the first reply. The logs may say `The Go service answered N to deferred work` or `Deferred work for the Go service failed`. Check that Go is up and that both services have the same `BACKEND_INTERNAL_SECRET` |
| "Thinking" that does not end | The same, and the bot could not change the message either. Discord drops it after 15 minutes |

- **The Go logs** are JSON lines. `interaction failed` is one failed command, with an `action` and a `detail`. `the bot is off` means it could not start, and its routes answer 503.
- **Just after `BACKEND_INTERNAL_SECRET` changes,** commands already in progress fail in the second way.
- **To undo a bad release,** use `git revert`, or Instant Rollback in Vercel after reading [Rolling back](#rolling-back). Register the commands again if their options changed.

After a release that touches reminders, check that the next 15:00 UTC run is `succeeded` and that the 17:00 run did nothing.

## Deploy order

**The bot's migrations go first, then the code.** A merge into `main` deploys the code by itself. Nothing applies the bot's migrations except you, so follow this order for every release that has one.

**Removing something takes two releases.** First release the code that no longer uses the column, table or grant. Remove it with a migration in a later release. `buzzctl migrate up bot` runs every waiting file, so never put a migration that adds a grant and one that drops an object in the same release.

`<branch>` is the branch you are about to merge into `main`, normally `dev`.

1. Check that the branch is up to date with `main`. In a throwaway checkout:

   ```sh
   git fetch origin
   git switch --detach origin/main
   git merge-base --is-ancestor origin/main origin/<branch> || echo "behind main"
   ```

   If it prints `behind main`, bring the branch up to date and start again: rebase a branch of your own, or merge `main` into `dev` with a pull request. Otherwise steps 2 and 3 check the wrong set of migrations. If `main` moves before you merge, repeat these checks.

2. Check the branch's migrations. In the same checkout:

   ```sh
   git restore --source=origin/<branch> -- sites/backend/db/migrations/bot
   git diff --stat origin/main -- sites/backend/db/migrations/bot
   ```

   The diff must show only added files. A new file has the next number, such as `00002_<name>.sql`, and holds hand-written SQL under `-- +goose Up`. An applied file never changes.

3. Check that the code now live works on the new schema. Use a disposable local Postgres 17 in `TEST_DATABASE_URL`, as in [the README](README.md#tests-and-checks):

   ```sh
   cd sites/backend
   go test ./internal/db/bot/... ./internal/bot/... ./tests/bot/...
   ```

   Only tests that pin the schema should fail, such as exact audit values or which migration is last. Read each failure. If real code fails, split the change: add the new thing in one release, and remove the old thing in a later one.

4. Apply the migrations at a quiet time, as the owner, with the direct connection string. **Read the host in it first.**

   ```sh
   read -rs OWNER_URL
   cd sites/backend
   DATABASE_URL="$OWNER_URL" go run ./cmd/buzzctl migrate up bot
   ```

   It prints each migration it applied. A second run prints `bot: no pending migrations`. If it stops with `55P03` or `40P01`, the bot was using the table. Run it again.

5. Merge into `main`. Run the smoke checks that touch the change on the test server, and check the next `reminders` and `health_check` rows.

**If the code went out first,** the parts that need the migration fail, and a reminder run may send nothing. Apply the migration. The next run recovers.

### Rolling back

Instant Rollback changes the code and the cron times. It does not change the database, and no migration can be undone.

- The rollback changes the whole website. Read [Rolling back](../go-backend.md#rolling-back) in the backend guide first.
- Old code usually works on a newer schema if the migrations only added things. Step 3 checks this for one pair of versions only.
- **Never roll back past a security fix.**
- To undo a schema change, write a new migration. Never change the schema by hand.
- A deployment deleted after a [secret rotation](SECURITY.md#1-rotate) is no longer there to roll back to.

After [restoring the database](RECOVERY.md#restore-the-whole-database) to an earlier point, the schema is older than the code. Run the migrations before the bot takes traffic.

## Copying the data from a separate bot database

Only if the bot ran before on its own Neon project, with its tables in that database's `public` schema, and holds live data to keep. Skip this on a new install.

**This procedure has not been run. Try it on a Neon branch of the website's database first.** It writes data. Do it once.

1. Run the migrations in the website's database, as in [SETUP.md](SETUP.md#4-prepare-the-database), so the empty `discord_bot` tables exist.
2. Pause the bot: turn reminders off with `/config`, and do not deploy until the copy is checked.
3. Copy the data, with Postgres 17 tools and direct strings (pooling off). `OLD_URL` is the old owner's, and `NEW_URL` is the website's owner's:

   ```sh
   read -rs OLD_URL
   read -rs NEW_URL
   pg_dump --data-only --no-owner --no-privileges \
     --schema=public --schema=history --exclude-table=public.schema_migrations \
     --file=bot-data.sql "$OLD_URL"
   sed -e 's/\bpublic\./discord_bot./g' -e 's/\bhistory\./discord_bot./g' bot-data.sql > bot-data-new.sql
   { echo 'SET session_replication_role = replica;'; cat bot-data-new.sql; } \
     | psql -v ON_ERROR_STOP=1 --single-transaction "$NEW_URL"
   ```

   The `SET` line stops foreign keys being checked, so rows can load in any order. Neon's owner role may set it. If it is refused, stop and ask the owner what to do.

4. Compare each count with the same table in the old database, where `row_versions` is in the schema `history`:

   ```sql
   SELECT count(*) FROM discord_bot.events;
   SELECT count(*) FROM discord_bot.tasks;
   SELECT count(*) FROM discord_bot.row_versions;
   ```

5. Point `DISCORD_BOT_DATABASE_URL` in Vercel at the new `bot_app` string, and redeploy.
6. Turn reminders back on, and watch the next `reminders` row in `job_runs`.
7. Delete `bot-data.sql` and `bot-data-new.sql`. They hold member IDs and task text.
8. Keep the old project for a term without writing to it, then delete it.

## Member data retention

**No retention period is set. The owner has not decided one.** Nothing removes member data on a schedule. Nobody has checked whether the club or the university has rules about it.

| Where | What it holds | How long |
| --- | --- | --- |
| `events`, `tasks` | Discord IDs of assignees and creators, task text, event names | No limit. A deleted row stays |
| `row_versions` | Old copies of events, tasks, steps, settings, forums and `/setup` drafts | No limit |
| `config_audit` | Who changed settings, role and forum IDs | No limit |
| `task_reassignments` | Who reassigned a task | No limit |
| `reminder_log`, `event_reminder_log` | Which reminder went out, and when | No limit |
| `job_runs` | Counts and event IDs | No limit |
| `interaction_claims` | Interaction IDs | One day |
| Neon's history | Everything above | The plan's restore window |
| Manual exports | Everything above | Keep only the last two |
| Vercel's logs | Fixed text, IDs and error codes | One hour on Hobby |
| Discord | The bot's posts and mentions | The bot does not remove them |

The bot has no column for names, but people can type a name into a task or an event.

**A member leaves.** The bot is not told. Their tasks stay assigned, and reminders keep going to the post. An officer has to reassign or delete those tasks.

**Someone asks for their data to be removed.** There is no procedure yet. Tell them what is kept, and that no removal process exists. What works today:

- `/task edit` and `/task delete` change what the bot shows. The old text stays in row history, Neon's history and exports.
- Removing rows for good needs a migration written for it, because the bot cannot delete rows.
- Neon's history expires by itself. Delete the export files by hand.

**The owner has to decide:** how long to keep each row above, who answers a removal request, how a removal fits with never deleting rows, and whether club or university rules apply.
