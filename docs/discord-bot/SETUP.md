# Setup

The steps to set the bot up from nothing, on the club's own new Discord and Neon accounts. You make one Discord app and one Neon project, and the bot runs in buzz's Vercel project, which deploys `main`. You first point it at a private test server, run the smoke checks there, then add the club's server.

Dashboards move. Where a step says **check this in the dashboard**, the label or place was not confirmed, so look for it and note any difference here.

## Before you start

You need:

- A Mac or Linux computer with the Bun version in the root `package.json`, the Go toolchain (the `toolchain` line of `sites/backend/go.mod`, which any Go 1.21 or later fetches), Git, Bash, curl, OpenSSL and `psql` 16 or later.
- A password manager, and a passkey or security key.
- A second Discord account, to act as an ordinary member.
- Administrator on the club's server, or someone who has it.

Get the code and check it:

```sh
git clone git@github.com:GT-SASE/buzz.git
cd buzz
bun install --frozen-lockfile
bun run gitleaks:install
bun run hooks:install
bun run check
```

**Expect:** the checks pass.

Keep your own tools' files out of Git. For each one, run `printf '%s\n' '<file>' >>"$(git rev-parse --git-path info/exclude)"`.

## 1. Secure the four accounts

Use a long-lived personal email for recovery, not a university one, and save every recovery code in the password manager.

- **GitHub:** under Settings > Password and authentication, turn on two-factor authentication and add a passkey. Under Settings > Emails, turn on "Keep my email addresses private" and "Block command line pushes that expose my email". Then `git config user.email` must show your GitHub noreply address.
- **Discord:** under User Settings > My Account, register a security key, and save the backup codes.
- **Vercel:** sign up with your GitHub account, because Hobby checks that a commit's author is the account's owner. Add a passkey and two-factor authentication under Account Settings > Authentication.
- **Neon:** sign up with your GitHub account. Turn on Neon's own two-factor option if there is one. Check this in the dashboard.

## 2. Create a private test server

1. In Discord, turn on User Settings > Advanced > Developer Mode.
2. Create a server of your own, and invite only your second account.
3. Create five roles with no extra permissions: `Test E-board`, `Test Events Directors`, `Test Events Committee`, `Test Treasury` and `Test Marketing`.
4. Create a forum channel called `test-events`. If the option is missing, turn on Community in Server Settings.
5. Right-click the server icon, choose Copy Server ID and keep it.

## 3. Create the Discord app

1. In the Discord Developer Portal, choose **New Application**.
2. On General Information, copy the Application ID and the Public Key. Neither is secret.
3. On the Bot page, choose Reset Token and save the token in the password manager. Discord shows it once.
4. On the Installation page, set Install Link to **None**, and under Installation Contexts turn **User Install** off.
5. On the Bot page, turn **Public Bot** off. Leave **Requires OAuth2 Code Grant** and all three privileged gateway intents off. Save.

**Failure looks like:** "Private application cannot have a default authorization link". Set Install Link to None first.

Do not set the Interactions Endpoint URL yet.

## 4. Prepare the database

The bot has no database of its own. It keeps its tables in a schema called `discord_bot` inside buzz's existing Neon database, apart from buzz's tables in `public`. The bot logs in as `bot_app`, which can use `discord_bot` and nothing in `public`. Do these steps once, and never run them against anything but the project that holds buzz's database.

This needs Postgres 17 or newer, which buzz's project already is. You need the owner's connection string (`neondb_owner`, the same role buzz's migrations run as), with connection pooling off. In the project's **Connect** dialog, choose the owner and the database, turn pooling off, and change `sslmode=require` at the end to `sslmode=verify-full`.

### Make the schema and `bot_app`

In Neon's SQL editor, signed in as the owner, run this. Make the password first with `openssl rand -hex 32` and save it in the password manager. The schema has to exist before the first migration, because the migration tool (goose) keeps its record of applied migrations in `discord_bot.goose_db_version`.

```sql
CREATE SCHEMA IF NOT EXISTS discord_bot;
CREATE ROLE bot_app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS PASSWORD '<password>';
```

If `bot_app` already exists (a second run), use `ALTER ROLE bot_app PASSWORD '<password>';` instead. The migrations give `bot_app` its grants on `discord_bot`. The first one also makes the role, with its timeouts, when it is missing (a database test server has none), but never sets a password. A role made as above is checked: one with superuser, bypassrls, inherit or createrole is refused, and its timeouts are set either way, which takes the owner who made it. They create nothing in `public` and change nothing there, including its grants and the owner's default privileges.

### Run the migrations

From `sites/backend`, with the owner's string. `buzzctl migrate up bot` applies the files in `db/migrations/bot` and keeps its record in `discord_bot.goose_db_version`.

```sh
read -rs OWNER_URL
cd sites/backend
DATABASE_URL="$OWNER_URL" go run ./cmd/buzzctl migrate up bot
```

**Expect:** `OK    up 00001_baseline.sql`. Run it again and it prints `bot: no pending migrations` and changes nothing; two at once take turns.

**A database the old Drizzle migrator already migrated** (production) has every table, so `up` stops with `built by Drizzle`. Run `DATABASE_URL="$OWNER_URL" go run ./cmd/buzzctl migrate adopt bot` once instead, with a `pg_dump` of the server's major version on the PATH (or in `PG_DUMP`). It checks that the schema is the one the Drizzle migrations left, with a read-only dump, records the baseline as applied, and changes nothing else; on a difference it prints the lines and records nothing.

**Failure looks like:** `permission denied`. Use the project's owner role, never `bot_app`. `schema "discord_bot" does not exist` means the SQL above was not run.

### Build the bot's connection string

It has this shape, with the host and database from the Connect dialog:

```text
postgresql://bot_app:<password>@<host>/<database>?sslmode=verify-full
```

Use the pooled host (the one with `-pooler` in its name) for the bot, the owner's direct host only for migrations. The bot sets no `search_path` and needs none: every statement names `discord_bot`. A hex password needs no encoding. Save the string in the password manager, then check it:

```sh
read -rs BOT_URL
psql "$BOT_URL&sslrootcert=system" -c 'SELECT current_user;' -c 'SELECT count(*) FROM discord_bot.events;'
unset OWNER_URL BOT_URL
```

**Expect:** `bot_app`, then a count of 0 on a new schema.

**Failure looks like:** `password authentication failed`. Check the password and its encoding.

## 5. Add the bot to the buzz Vercel project

The bot has no project of its own. From `main` the buzz web app serves `POST /api/discord/interactions`, which relays to the Go service, and the Go service serves `GET /api/cron/discord-reminders`, which `vercel.toml` rewrites to it. The two crons are in `vercel.toml`. The examples below use `https://buzzsase.vercel.app`.

### Generate the cron secret

Skip this if the project already has a `CRON_SECRET`. The elections cron uses it too, and Vercel sends only one.

```sh
openssl rand -hex 32 | tr -d '
' | pbcopy
```

This copies 64 characters with no newline on a Mac. On Linux, leave off `| pbcopy` and copy only the 64 characters.

### Add the settings

Under the buzz project's Settings > Environment Variables, add each with **Production** as the only environment:

| Name                       | Type   | Value                                      |
| -------------------------- | ------ | ------------------------------------------ |
| `DISCORD_APP_ID`           | Config | The Application ID                         |
| `DISCORD_PUBLIC_KEY`       | Config | The Public Key                             |
| `DISCORD_BOT_TOKEN`        | Secret | The bot token                              |
| `ALLOWED_GUILD_IDS`        | Config | The test server's ID                       |
| `DISCORD_BOT_DATABASE_URL` | Secret | `bot_app`'s connection string, from step 4 |
| `CRON_SECRET`              | Secret | The value you just generated, if new       |

The Go service reads all six. The web app reads only `DISCORD_PUBLIC_KEY` of them (it also needs `PRIVATE_API_URL` and `BACKEND_INTERNAL_SECRET`, below): it does not need `DISCORD_APP_ID`, `ALLOWED_GUILD_IDS`, `DISCORD_BOT_TOKEN` or `DISCORD_BOT_DATABASE_URL`. Never put the owner's connection string in Vercel. buzz's own `DATABASE_URL` is a different role and stays as it is.

Leave Deployment Protection on Standard Protection. All Deployments would block Discord too, and a Protection Bypass for Automation or a shareable link would let anyone past it.

### Redeploy and test

Redeploy from the Deployments page, because a deployment only picks up settings made before it.

**Expect:** the deployment reaches Ready, and Settings > Cron Jobs lists `/api/cron/discord-reminders` twice, beside `/api/cron/elections`.

```sh
curl -i -X POST https://buzzsase.vercel.app/api/discord/interactions
curl -i https://buzzsase.vercel.app/api/cron/discord-reminders
```

**Expect:** 401 `invalid request signature`, then 401 `unauthorized`. Logs show no `CRON_SECRET is unset or shorter than 32 characters`.

**Failure looks like:** a Vercel login page. Use the production domain, not a deployment's own URL.

### The Go service

Every command and the daily reminders run in the Go service, so it needs the six settings above, each for Production only. Both services need `BACKEND_INTERNAL_SECRET` (Secret, generated like the cron secret, at least 32 characters), and the buzz web service needs `PRIVATE_API_URL`. Check `bot_app` logs in once, because the service does not check at start, which would cost a query before Discord's 3 second deadline. Paste the URL when `read` waits, so it stays out of your shell history:

```sh
read -rs BOT_URL; psql "$BOT_URL&sslrootcert=system" -tA -c 'SELECT current_user, rolsuper, rolbypassrls FROM pg_roles WHERE rolname = current_user'; unset BOT_URL
```

**Expect:** `bot_app|f|f`: the role, and neither superuser nor able to bypass row-level security. Then check the routes, pasting the secret the same way:

```sh
curl -i -X POST <Go service>/internal/discord/interactions
read -rs S; printf 'x-buzz-internal: %s\n' "$S" | curl -i -X POST -H @- <Go service>/internal/discord/interactions; unset S
```

**Expect:** 401 `internal secret required`, then 401 `invalid request signature`. A `DISCORD_BOT_DATABASE_URL` that does not parse answers 503 `the bot is unavailable` and logs the setting's name, and the rest of the service runs.

## 6. Connect Discord

On the app's General Information page, set Interactions Endpoint URL to `https://buzzsase.vercel.app/api/discord/interactions` and save.

**Expect:** it saves.

**Failure looks like:** "could not be verified". Check that `DISCORD_PUBLIC_KEY` is this app's and was set before the last deployment, and that Logs show no `DISCORD_PUBLIC_KEY must be 64 hex characters`.

## 7. Invite the bot and register commands

1. On the app's OAuth2 page, open the URL Generator. Choose the scopes `bot` and `applications.commands` and tick no permissions. The URL must contain `permissions=0`.
2. Open the URL and choose the test server. The bot joins and shows as offline, which is normal.
3. On `test-events`, open Edit Channel > Permissions, add the bot, and allow only View Channel, Send Messages and Send Messages in Threads. Discord may call the last two Create Posts and Send Messages in Posts. Leave Manage Threads off.
4. Register the commands with `buzzctl`, which sends the commands the Go router answers. It reads `DISCORD_APP_ID`, `DISCORD_BOT_TOKEN` and `ALLOWED_GUILD_IDS` from the environment. Paste the token when `read` waits, so it stays out of your shell history, and run from `sites/backend`:

   ```sh
   read -rs DISCORD_BOT_TOKEN
   export DISCORD_BOT_TOKEN DISCORD_APP_ID=<application id> ALLOWED_GUILD_IDS=<test-server-id>
   cd sites/backend
   go run ./cmd/buzzctl discord register <test-server-id>
   unset DISCORD_BOT_TOKEN
   ```

**Expect:** `Registered N command(s) in server <id>`. Then `/ping` in the test server replies `Pong!`. Register again whenever the commands change.

The command refuses to run while a command is missing from the Go router, because registering replaces the server's whole command list, and `go run ./cmd/buzzctl discord register --print` shows the commands without sending them.

| Failure                               | Meaning                                 |
| ------------------------------------- | --------------------------------------- |
| `... is not in ALLOWED_GUILD_IDS`     | The ID differs from `ALLOWED_GUILD_IDS` |
| `Discord answered 401 for server ...` | The token is wrong or was reset         |
| `Discord answered 403 for server ...` | The bot has not joined that server      |
| `Invalid configuration for ...`       | That setting is missing or malformed    |

## 8. Run `/setup` and `/config`

As a server Administrator, run `/setup` and choose a role for each option, then click Confirm within an hour:

| Option                  | Role                    |
| ----------------------- | ----------------------- |
| `eboard_role`           | `Test E-board`          |
| `events_directors_role` | `Test Events Directors` |
| `events_committee_role` | `Test Events Committee` |
| `treasury_role`         | `Test Treasury`         |
| `marketing_role`        | `Test Marketing`        |

**Expect:** `Saved.` and the five roles.

Then run `/config` and choose `test-events` in **Add a managed forum**.

**Expect:** `Added` and the forum listed.

**Failure looks like:** `The bot is missing these permissions in that forum: ...`. Grant them as in step 7.

## 9. Add flood protection and usage alerts

Under Firewall > Configure, add these rules, each first with action **Log**. Watch the traffic for 10 minutes, including a `/ping`, then set the final action and publish. Check the operator names in the dashboard.

| Rule                 | If                                                                                | Then                            |
| -------------------- | --------------------------------------------------------------------------------- | ------------------------------- |
| Signed requests only | Path is `/api/discord/interactions` and header `x-signature-ed25519` is missing | Deny                            |
| Rate limit by IP     | Path is `/api/discord/interactions`                                               | Rate limit, 100 per 60 s, by IP |

Under Settings > My Notifications, keep "Usage increased" and "Usage limit reached" on.

## 10. Run the smoke checks

Work through [STAGING_CHECKLIST.md](STAGING_CHECKLIST.md) on the test server. Do not add the club's server until every check passes, or you have written down why you accept a failure.

## 11. Add the club's server

1. Add the club server's ID to `ALLOWED_GUILD_IDS`, comma-separated, and redeploy. Keep the test server's ID if you want to run smoke checks there later.
2. As the app's owner, with Manage Server on the club's server, invite the bot with the same URL as in step 7.
3. Grant the three permissions on each forum the bot should post in.
4. Register the commands in the club server as in step 7, with the club server's ID in `ALLOWED_GUILD_IDS` of your shell.
5. Run `/setup` with the club's five roles, and add the forums in `/config`.
6. Tell the officers that **Turn reminders off** in `/config` stops all reminders.

To let a second person act on the Discord app, move it to a team, as [HANDOFF.md](HANDOFF.md) says.

## 12. Backups

1. Write down Neon's restore window for the project, from its settings in the Neon console.
2. Once `/setup` has run, take the first [manual export](RECOVERY.md#a-manual-export) and keep it private.
3. Rehearse restoring it into a new, empty Neon project before real data arrives.

## When you are done

- Close the shell you registered commands from, or `unset DISCORD_BOT_TOKEN` in it.
- Keep a private note of which account owns what, where the next maintainer can find it.
- Update the status line in `README.md`.
