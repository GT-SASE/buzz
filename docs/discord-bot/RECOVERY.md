# Recovery

How to get data back. For a leaked secret, read [SECURITY.md](SECURITY.md#if-a-secret-leaks).

| What happened | Use |
| --- | --- |
| One event or task was changed, closed or deleted by mistake | [Undoing a change](#undoing-a-change). Deletes are soft, and old versions are kept |
| Damage to many rows | [Restore the whole database](#restore-the-whole-database) |
| Damage older than Neon's restore window, or a lost account | [A manual export](#a-manual-export) |

## Restore the whole database

**The bot shares its database with the website, so this takes the website's data back too:** members, check-ins and votes. Read [Accounts and privacy](../officer-handover.md#5-accounts-and-privacy) about members who were removed. To look at old data without changing anything, restore into a new Neon branch.

1. Turn reminders off with `/config`.
2. Restore with [Neon's point-in-time restore](https://neon.com/docs/postgres/backup-restore/branch-restore).
3. Turn reminders off again. The restore brings back the old setting. If `/config` fails, do step 4 first.
4. Set `bot_app`'s password again, as the owner: `ALTER ROLE bot_app PASSWORD '<password>';`.
5. Run `go run ./cmd/buzzctl migrate up bot` in `sites/backend` as the owner, as in [SETUP.md](SETUP.md#4-prepare-the-database).
6. Check the data, then turn reminders back on.

## A manual export

Take one before a risky migration, and otherwise once a term. Use a Postgres 17 `pg_dump` and the owner's direct connection string (pooling off). Paste the string when `read` waits.

```sh
read -rs OWNER_URL
pg_dump --format=custom --no-owner --schema=discord_bot \
  --file="bot-$(date +%Y-%m-%d).dump" "$OWNER_URL"
pg_restore --list "bot-$(date +%Y-%m-%d).dump" | head
unset OWNER_URL
```

The file holds member IDs and task text. Encrypt it, keep it private and out of this repository, and keep only the last two.

## Undoing a change

Run these as the owner, in Neon's SQL editor or `psql`.

- Each `UPDATE` should change 1 row.
- Discord is not updated. An event's overview stays as it was until its next change.
- These keep no history of their own. Keep `updated_at = now()` in each.
- Keep the `EXISTS` part where there is one. Nothing else stops you reopening a task under a closed event.

**Find the full IDs first:**

```sql
SELECT id, name, event_date, status, deleted_at FROM discord_bot.events WHERE name ILIKE '%<part of the name>%';
SELECT id, description, due_date, status, deleted_at FROM discord_bot.tasks WHERE event_id = '<event id>';
```

**Reopen a closed event:**

```sql
UPDATE discord_bot.events SET status = 'active', updated_at = now()
WHERE id = '<event id>' AND status = 'closed' AND deleted_at IS NULL;
```

**Reopen a task marked done.** Its event must be active and not deleted.

```sql
UPDATE discord_bot.tasks SET status = 'open', completed_at = NULL, updated_at = now()
WHERE id = '<task id>' AND status = 'done'
  AND EXISTS (SELECT 1 FROM discord_bot.events AS event
              WHERE event.id = tasks.event_id AND event.status = 'active' AND event.deleted_at IS NULL);
```

**Undelete an event and the tasks deleted with it:**

```sql
WITH gone AS (SELECT id, deleted_at FROM discord_bot.events WHERE id = '<event id>'),
tasks AS (
  UPDATE discord_bot.tasks AS task SET deleted_at = NULL, updated_at = now() FROM gone
  WHERE task.event_id = gone.id AND task.deleted_at = gone.deleted_at RETURNING 1
)
UPDATE discord_bot.events SET deleted_at = NULL, updated_at = now()
WHERE id = '<event id>' AND deleted_at IS NOT NULL;
```

If this fails with `23505` on `events_live_thread_uq`, another event now has its post. Also set `thread_id = NULL, overview_message_id = NULL, thread_status = 'pending'` on the event, then run `/event link` in a new post.

**Undelete one task.** Check first that its event is not deleted.

```sql
UPDATE discord_bot.tasks SET deleted_at = NULL, updated_at = now() WHERE id = '<task id>' AND deleted_at IS NOT NULL;
```

**Put back an earlier version of a task.** List the versions, newest first, then use the `id` of the one you want:

```sql
SELECT id, changed_at, old_row FROM discord_bot.row_versions
WHERE source_table = 'tasks' AND row_id = '<task id>' ORDER BY id DESC;
UPDATE discord_bot.tasks AS task
SET assignee_id = version.old_row ->> 'assignee_id',
    description = version.old_row ->> 'description',
    due_date = (version.old_row ->> 'due_date')::date,
    updated_at = now()
FROM discord_bot.row_versions AS version
WHERE version.id = <version id> AND version.source_table = 'tasks' AND task.id::text = version.row_id;
```
