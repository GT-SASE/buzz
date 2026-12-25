# Security

**If a secret leaked, go to [If a secret leaks](#if-a-secret-leaks) now.**

## Reporting a vulnerability

Report it privately, by email, as the repository's [security policy](../../.github/SECURITY.md#reporting) says. Do not open a public issue.

Say what you found, how to reproduce it and what it could affect. Leave out real secrets and personal data. This is a volunteer project, so there is no guaranteed response time.

Only the latest commit on `main` is supported.

## What protects the bot

The aim is to keep likely failures small and recoverable. The tests use stand-ins for Discord, Vercel and Neon, so only [STAGING_CHECKLIST.md](STAGING_CHECKLIST.md) proves these against the real services. Some also depend on dashboard settings, which [SETUP.md](SETUP.md) lists.

| Area | Protection |
| --- | --- |
| Requests from Discord | The signature is checked on the raw body, twice: by the web app and by Go. Refused: a timestamp over 5 minutes off, a body over 64 KB, another application, a server not in `ALLOWED_GUILD_IDS` |
| Private Go routes | `/internal/discord/*` answers only with `BACKEND_INTERNAL_SECRET`. The interaction token is encrypted between the two requests |
| Cron address | It is public, so it needs `CRON_SECRET`, at least 32 characters. If that is unset or too short, every call is refused |
| Permissions | Refused unless a rule allows it. They are read from each signed request and never cached. A button or typed ID can name a row but grants nothing |
| Replays | A command that changes something runs once per interaction |
| Database | The bot logs in as `bot_app`, which owns nothing, cannot touch the website's tables, and has only the grants it needs |
| Messages | Text from members is escaped. Invites and masked links are refused in task text and event names. Only the named people and roles are pinged |
| Where it posts | One client sends everything, and only to managed forums. The linter fails on any other HTTP call |
| Discord permissions | Invited with `permissions=0`, then three permissions per forum. It also gets whatever `@everyone` has, so keep that role narrow |
| Logs | Fixed text, IDs and error codes. Never a request body or a token |
| Dependencies | `go.sum` and `bun.lock` pin versions, and Actions are pinned by SHA. Dependabot waits a few days before it proposes a release, and never merges by itself |
| Recovery | Soft deletes, row history, Neon's restore and private exports |

### What the database enforces

The database has no triggers or functions. This matters when someone else gets `bot_app`'s login, because they skip the bot's code.

| Enforced by the database, whoever writes | Enforced only by the bot's code |
| --- | --- |
| Every check, key and unique index | Saving the old version of a changed row, and the audit row of a settings change |
| No `DELETE` or `TRUNCATE`, except interaction claims over a day old | A deleted row stays deleted, and a closed event stays closed |
| Which columns `bot_app` can change. `events` and `tasks` are open as a whole | Limits on tasks, reassignments and people per step, and the order of steps |
| `row_versions` can be added to, but not read, changed or removed | Checks that a row did not change since it was read |

**If you add a function to the website's schema, `public`,** run `REVOKE EXECUTE ... FROM PUBLIC` on it. Otherwise Postgres lets every role run it, `bot_app` included.

### Risks that remain

- **Discord admins.** An Administrator, or anyone who can manage roles, can give themselves access to the bot. The bot is not told.
- **A stolen token or database login** bypasses the bot's code. Rotating it stops further use but undoes nothing. Row history covers most tables, but not the reminder logs, job runs or reassignment counts. A Neon branch restored to before the leak shows those.
- **A stolen maintainer account** on GitHub, Vercel, Neon or Discord defeats everything here. Two-factor authentication is required on all four.
- **An officer, or a stolen officer account,** can ping people with a persuasive message and a URL. The URL cannot be clicked, but it can be copied. Some actions [record nobody](#what-can-be-attributed).
- **Officers read more than Discord shows them.** The bot shows them events in forums they cannot open.
- **A captured autocomplete request** can be replayed for 5 minutes, and shows up to 25 task or event choices its sender could see. Getting one needs a compromised host or proxy. This is accepted: preventing it would cost a database write per key press.
- **A flood of requests** can use up Hobby's limits and take the bot offline, in most cases for 30 days. The firewall rules reduce this. It costs no money.
- **Missed or repeated reminders.** Vercel Cron does not retry. A task reminder can be late, or sent twice after a crash. An event reminder is lost if both runs of its day fail. Nothing alerts you, so [check each week](RUNBOOK.md#where-to-look).
- **A compromised dependency** would run with access to every secret.
- **Short logs.** Hobby keeps them for one hour.
- **Not tested on Neon.** The grants are tested on Postgres 18 in CI, and Neon runs 17. Nobody has tried a restore on Neon.

### Limits of the pre-push hook

The hook does not run:

- on `git push --no-verify`
- in a clone where `bun run hooks:install` was never run, or a checkout without `.githooks/`
- on commits made on GitHub's website or through its API

CI is the second check. It scans every commit on every ref, with gitleaks' default rules and three of our own in `config/gitleaks/gitleaks.toml`: Discord bot tokens, Discord webhook URLs and passwords in Postgres URLs. GitHub's secret scanning and push protection also cover a public repository.

No scan finds these:

- A secret in a format it does not know.
- A secret in a commit that was force-pushed away. A green run does not clear it. Rotate it.
- `.env` files, database dumps and commit emails. Keep the files out, and set `git config user.email` to your GitHub noreply address.
- Real names and Discord IDs. Only review catches those.

## If a secret leaks

**Rotate first, then clean up.** A secret is compromised from the moment it reaches a remote, a log or a chat, even if it was removed seconds later. Removing it from Git does not revoke it.

### 1. Rotate

1. Replace the secret:

   | Secret | What to do |
   | --- | --- |
   | `DISCORD_BOT_TOKEN` | Reset it in the Discord Developer Portal, on the application's Bot page. Then follow [After a bot token leak](#after-a-bot-token-leak) |
   | `DISCORD_BOT_DATABASE_URL` (`bot_app`'s password) | Generate a password with `openssl rand -hex 32`. As the owner, in Neon's SQL editor or `psql`, run `ALTER ROLE bot_app PASSWORD '<new password>';`. Put it into the URL. The old password stops working at once, so the bot fails until the redeploy is live |
   | `CRON_SECRET` | Generate a new value with `openssl rand -hex 32` |
   | `BACKEND_INTERNAL_SECRET` | Generate a new value with `openssl rand -hex 32` (at least 32 characters). Both services must get the same value. Then read the note below |
   | The owner role's password | Reset it for that role in the Neon console. Check this in the dashboard. Keep the bot's copy in a password manager only. The website's `DATABASE_URL` must be updated if it uses that role |

2. Put the new value in Vercel, everywhere it is used, and redeploy.
3. Check that the old value is refused.
4. After a database password change, close the connections that are still open. As the owner:

   ```sql
   SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename = 'bot_app';
   ```

5. **Delete the old deployments.** They can keep the old settings, and each has its own URL. Standard Protection blocks the public from those, but do not rely on it alone. First check that the current deployment works, because the deleted ones are no longer there to roll back to. Then open Deployments in Vercel, select each deployment made before the rotation, and choose Delete from its menu. Keep the current one.

**`BACKEND_INTERNAL_SECRET` opens the whole Go service, not only the bot.**

- Until both services have the new value, the web app is refused (401), and members see "Something went wrong".
- Review the Go service's logs for `/rpc` and `/internal/*` calls during the whole time it was exposed.
- Whoever has the old value can open encrypted interaction tokens captured in that time. A token works for 15 minutes.
- `/internal/discord/*` also needs Discord's signature, so look for refused calls there rather than changed data.

### 2. Check for misuse

- Review Discord's audit log, Vercel's logs and the project's activity in Neon, from before the leak to the rotation.
- Compare the data with row history, and restore what is wrong, as in [RECOVERY.md](RECOVERY.md). History covers `events`, `tasks`, `event_steps`, `event_step_assignees`, `guild_config`, `managed_channels` and `setup_drafts`.
- If member data may have been exposed, tell the affected people and the organisation's leadership.

#### After a `DISCORD_BOT_DATABASE_URL` leak

The login could change events, tasks, settings and reminder records directly, without the bot's checks. [What the database enforces](#what-the-database-enforces) lists what it could not do. It could undelete a row or reopen a closed event.

1. Rotate `bot_app`'s password as above.
2. Compare `guild_config` and `managed_channels` with `discord_bot.row_versions` and `config_audit` from before the leak.
3. Look for a `guild_config.version` ahead of its latest `config_audit.version_after`. It means a change that wrote no audit row.
4. Fix anything wrong with `/setup` or `/config`.
5. Check that the next `reminders` row in `job_runs` succeeds.

Do not trust `actor_id` or `created_by` for that time.

#### After a bot token leak

1. Reset the token as above.
2. On the app's General Information page in the Developer Portal, check that the Interactions Endpoint URL and the other settings are yours.
3. Put the command list back: run `go run ./cmd/buzzctl discord register <guild-id>` from `sites/backend` for each server, as in [SETUP.md](SETUP.md#7-invite-the-bot-and-register-commands).

#### What can be attributed

Use this after a stolen officer account, to find out which account to remove. It was decided not to record more.

| Action | What records who did it |
| --- | --- |
| Settings and role changes | `config_audit.actor_id` |
| Creating an event | `events.created_by` |
| Assigning a task | `tasks.created_by`, and the notice in the post |
| Changing a task's person | `task_reassignments.actor_id`, and the notice in the post |
| Closing or deleting an event | Only a note in the event's post, if it has a post and the note was sent |
| `/event link` | `events.created_by` if it made a new event. Nothing if it attached an existing one |
| Editing a task's text or date | Nothing |
| Marking a task done, or deleting it | Nothing |

Where nobody is recorded, row history still shows the change and the time. After a `DISCORD_BOT_DATABASE_URL` leak, no column is proof for that time. Anyone with the right in Discord can edit or delete a post.

### 3. Clean up

Do this only after rotating.

1. Remove the secret from history in a fresh clone, for example with `git filter-repo`. Rewrite every ref that can reach it: branches, tags and notes.
2. Tell any collaborators, then force-push the rewritten branches, tags and notes. Have them clone again rather than pull.
3. `refs/pull/*` refs are read-only and keep the old commits. If the commit was ever visible to others, ask GitHub Support to remove them and purge cached views.
4. Forks keep their own copies. Find them and ask their owners to delete or clean them, or ask GitHub Support for help.
5. Check that history is clean:

   ```sh
   .tools/gitleaks git . --config config/gitleaks/gitleaks.toml --redact --ignore-gitleaks-allow --no-banner --log-opts="--all -m --text --no-color"
   ```

### 4. Learn from it

Write down what leaked, how and when, without repeating the value. If the scanner missed it, add a rule to `config/gitleaks/gitleaks.toml`. Check that the rule fires on a sample made at runtime, never on a real value.
