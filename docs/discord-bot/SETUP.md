# Setup

How to set the bot up from nothing. You make one Discord app, add the bot's tables to the website's Neon database, and add settings to the website's Vercel project, `buzz`. You test on a private server first, then add the club's server.

Dashboards change. Where a step says **check this in the dashboard**, nobody has confirmed the label or place. Look for it, and correct this page.

## Before you start

You need:

- A Mac or Linux computer with Git, Bash, curl, OpenSSL, `psql` 16 or later, Bun at the version in the root `package.json`, and Go 1.21 or later, which fetches the exact version.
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

For recovery, use a personal email you will keep, not a university one. Save every recovery code in the password manager.

- **GitHub:**
  - Under Settings > Password and authentication, turn on two-factor authentication and add a passkey.
  - Under Settings > Emails, turn on "Keep my email addresses private" and "Block command line pushes that expose my email".
  - Check that `git config user.email` shows your GitHub noreply address.
- **Discord:** under User Settings > My Account, register a security key and save the backup codes.
- **Vercel:** sign up with your GitHub account, because Hobby checks that a commit's author is the account's owner. Under Account Settings > Authentication, add a passkey and two-factor authentication.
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
4. On the Installation page, set Install Link to **None**. Under Installation Contexts, turn **User Install** off.
5. On the Bot page, turn **Public Bot** off. Leave **Requires OAuth2 Code Grant** and all three privileged gateway intents off. Save.

**If it says** "Private application cannot have a default authorization link", set Install Link to None first.

Do not set the Interactions Endpoint URL yet.

## 4. Prepare the database

The bot's tables go in a schema called `discord_bot`, inside the website's Neon database. The bot logs in as `bot_app`, which cannot touch the website's tables. Do this once, and only on the Neon project that holds the website's database. It needs Postgres 17 or newer, which that project has.

Get the owner's connection string first. In the project's **Connect** dialog:

1. Choose the owner (`neondb_owner`) and the database.
2. Turn connection pooling off.
3. Change `sslmode=require` at the end to `sslmode=verify-full`.

### Make the schema and `bot_app`

Make a password with `openssl rand -hex 32` and save it in the password manager. Then run this in Neon's SQL editor, as the owner:

```sql
CREATE SCHEMA IF NOT EXISTS discord_bot;
CREATE ROLE bot_app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS PASSWORD '<password>';
```

If `bot_app` already exists, use `ALTER ROLE bot_app PASSWORD '<password>';` instead of the second line.

The schema must exist before the first migration, because the record of applied migrations lives in it. The migration refuses a `bot_app` that has superuser, bypassrls, inherit or createrole.

### Run the migrations

They give `bot_app` its permissions, and change nothing in the website's schema, `public`.

```sh
read -rs OWNER_URL
cd sites/backend
DATABASE_URL="$OWNER_URL" go run ./cmd/buzzctl migrate up bot
```

Paste the owner's string when `read` waits. It stays off the screen and out of your shell history.

**Expect:** `OK    up 00001_baseline.sql`. Run it again, and it prints `bot: no pending migrations` and changes nothing.

| If it says | Then |
| --- | --- |
| `permission denied` | Use the owner's string, never `bot_app`'s |
| `schema "discord_bot" does not exist`, or `the discord_bot schema does not exist` | Run the SQL above |
| `built by Drizzle` | The old migration tool already made the tables, as in production. Follow the next paragraph |

**A database built by Drizzle.** Run this once instead of `up`. It needs a `pg_dump` of the server's major version on the PATH, or its path in `PG_DUMP`:

```sh
DATABASE_URL="$OWNER_URL" go run ./cmd/buzzctl migrate adopt bot
```

It compares the schema with the expected one. If they match, it records the first migration as applied and changes nothing else. If they differ, it prints the lines and records nothing.

### Build the bot's connection string

Take the host and database from the Connect dialog. Use the pooled host, the one with `-pooler` in its name. The direct host is only for migrations. A hex password needs no encoding.

```text
postgresql://bot_app:<password>@<host>/<database>?sslmode=verify-full
```

Save the string in the password manager, then check it:

```sh
read -rs BOT_URL
psql "$BOT_URL&sslrootcert=system" -c 'SELECT current_user;' -c 'SELECT count(*) FROM discord_bot.events;'
psql "$BOT_URL&sslrootcert=system" -tA -c 'SELECT current_user, rolsuper, rolbypassrls FROM pg_roles WHERE rolname = current_user'
unset OWNER_URL BOT_URL
```

**Expect:** `bot_app`, a count of 0 on a new schema, then `bot_app|f|f`: neither a superuser nor able to bypass row-level security. The service does not check this login when it starts, so check it here.

**If it says** `password authentication failed`, check the password and its encoding.

## 5. Add the bot to the buzz Vercel project

The examples use `https://buzzsase.vercel.app`.

### Generate the cron secret

Skip this if the project already has a `CRON_SECRET`. The elections job uses it too, and Vercel sends only one.

```sh
openssl rand -hex 32 | tr -d '\n' | pbcopy
```

On a Mac this copies 64 characters with no newline. On Linux, leave off `| pbcopy` and copy only the 64 characters.

### Add the settings

Under Settings > Environment Variables, add each one with **Production** as the only environment:

| Name | Type | Value |
| --- | --- | --- |
| `DISCORD_APP_ID` | Config | The Application ID |
| `DISCORD_PUBLIC_KEY` | Config | The Public Key |
| `DISCORD_BOT_TOKEN` | Secret | The bot token |
| `ALLOWED_GUILD_IDS` | Config | The test server's ID |
| `DISCORD_BOT_DATABASE_URL` | Secret | `bot_app`'s connection string, from step 4 |
| `CRON_SECRET` | Secret | The value you just generated, if new |
| `BACKEND_INTERNAL_SECRET` | Secret | Leave it if the website already has one. If not, generate it like the cron secret (at least 32 characters) |

- The Go service reads all of them. The web app reads only `DISCORD_PUBLIC_KEY` and `BACKEND_INTERNAL_SECRET`, which must be the same for both. It also needs `PRIVATE_API_URL`, which `vercel.toml` sets.
- **Never put the owner's connection string in a bot setting.** The website's `DATABASE_URL` is a different role. Leave it as it is.
- Leave Deployment Protection on Standard Protection. All Deployments would block Discord too. A Protection Bypass for Automation or a shareable link would let anyone past it.

### Redeploy and test

Redeploy from the Deployments page. A deployment only picks up settings made before it.

**Expect:** the deployment reaches Ready, and Settings > Cron Jobs lists `/api/cron/discord-reminders` twice, beside `/api/cron/elections`.

```sh
curl -i -X POST https://buzzsase.vercel.app/api/discord/interactions
curl -i https://buzzsase.vercel.app/api/cron/discord-reminders
curl -i -X POST https://buzzsase.vercel.app/internal/discord/interactions
```

**Expect:**

1. 401 `invalid request signature`.
2. 401 `unauthorized`, and no `CRON_SECRET is unset or shorter than 32 characters` in the logs.
3. The website's 404 page. If it says `internal secret required`, a rewrite in `vercel.toml` makes the private routes public. Roll back.

| If you see | Then |
| --- | --- |
| A Vercel login page | Use the production domain, not a deployment's own URL |
| `the bot is off` in the logs | `DISCORD_BOT_DATABASE_URL` cannot be read. The rest of the site still runs |

## 6. Connect Discord

On the app's General Information page, set Interactions Endpoint URL to `https://buzzsase.vercel.app/api/discord/interactions` and save.

**Expect:** it saves.

**If it says** "could not be verified", check that `DISCORD_PUBLIC_KEY` is this app's and was set before the last deployment. The logs should show no `DISCORD_PUBLIC_KEY must be 64 hex characters`.

## 7. Invite the bot and register commands

1. On the app's OAuth2 page, open the URL Generator. Choose the scopes `bot` and `applications.commands`, and tick no permissions. The URL must contain `permissions=0`.
2. Open the URL and choose the test server. The bot joins and shows as offline, which is normal.
3. On `test-events`, open Edit Channel > Permissions and add the bot. Allow only View Channel, Send Messages and Send Messages in Threads. Discord may call the last two Create Posts and Send Messages in Posts. Leave Manage Threads off.
4. Register the commands. Paste the token when `read` waits:

   ```sh
   read -rs DISCORD_BOT_TOKEN
   export DISCORD_BOT_TOKEN DISCORD_APP_ID=<application id> ALLOWED_GUILD_IDS=<test-server-id>
   cd sites/backend
   go run ./cmd/buzzctl discord register <test-server-id>
   unset DISCORD_BOT_TOKEN
   ```

**Expect:** `Registered N command(s) in server <id>`. Then `/ping` in the test server replies `Pong!`.

This replaces the server's whole command list, so running it again is safe. Run it again whenever the commands change. It takes several server IDs at once. `go run ./cmd/buzzctl discord register --print` shows the commands without sending them.

| Failure | Meaning |
| --- | --- |
| `... is not in ALLOWED_GUILD_IDS` | The ID differs from `ALLOWED_GUILD_IDS`. Nothing was sent |
| `Discord answered 401 for server ...` | The token is wrong or was reset |
| `Discord answered 403 for server ...` | The bot has not joined that server |
| `Invalid configuration for ...` | That setting is missing or malformed |

## 8. Run `/setup` and `/config`

1. As a server Administrator, run `/setup`, choose a role for each option, and click Confirm within an hour:

   | Option | Role |
   | --- | --- |
   | `eboard_role` | `Test E-board` |
   | `events_directors_role` | `Test Events Directors` |
   | `events_committee_role` | `Test Events Committee` |
   | `treasury_role` | `Test Treasury` |
   | `marketing_role` | `Test Marketing` |

   **Expect:** `Saved.` and the five roles.

2. Run `/config` and choose `test-events` in **Add a managed forum**.

   **Expect:** `Added`, and the forum listed.

**If it says** `The bot is missing these permissions in that forum: ...`, grant them as in step 7.

## 9. Add flood protection and usage alerts

1. Under Firewall > Configure, add the two rules below, each with the action **Log** at first. Check the operator names in the dashboard.
2. Watch the traffic for 10 minutes, including a `/ping`.
3. Set the final action and publish.

| Rule | If | Then |
| --- | --- | --- |
| Signed requests only | Path is `/api/discord/interactions` and header `x-signature-ed25519` is missing | Deny |
| Rate limit by IP | Path is `/api/discord/interactions` | Rate limit, 100 per 60 s, by IP |

Under Settings > My Notifications, keep "Usage increased" and "Usage limit reached" on.

## 10. Run the smoke checks

Work through [STAGING_CHECKLIST.md](STAGING_CHECKLIST.md) on the test server. Do not add the club's server until every check passes, or you have written down why you accept a failure.

## 11. Add the club's server

1. Add the club server's ID to `ALLOWED_GUILD_IDS`, comma-separated, and redeploy. Keep the test server's ID if you want to run smoke checks there later.
2. As the app's owner, with Manage Server on the club's server, invite the bot with the URL from step 7.
3. Grant the three permissions on each forum the bot should post in.
4. Register the commands in the club server as in step 7, with its ID in `ALLOWED_GUILD_IDS` in your shell.
5. Run `/setup` with the club's five roles, and add the forums in `/config`.
6. Tell the officers that **Turn reminders off** in `/config` stops all reminders.

To let a second person manage the Discord app, move it to a team, as in [HANDOFF.md](HANDOFF.md#discord).

## 12. Backups

1. Write down Neon's restore window for the project, from its settings in the Neon console.
2. Once `/setup` has run, take the first [manual export](RECOVERY.md#a-manual-export) and keep it private.
3. Rehearse restoring it into a new, empty Neon project before real data arrives.

## When you are done

- Close the shell you registered commands from, or run `unset DISCORD_BOT_TOKEN` in it.
- Keep a private note of which account owns what, where the next maintainer can find it.
- Update the status line in [README.md](README.md).
