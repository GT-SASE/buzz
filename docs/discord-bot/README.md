# The events bot

A Discord bot for the SASE at Georgia Tech events team. It keeps events, tasks and deadlines, makes a forum post for each event, and reminds people about their own tasks.

**Status: v2, before launch.** Set it up with [SETUP.md](SETUP.md), then pass [STAGING_CHECKLIST.md](STAGING_CHECKLIST.md) before it joins the club's server.

| I want to | Read |
| --- | --- |
| Set the bot up from nothing | [SETUP.md](SETUP.md) |
| Check it on a test server | [STAGING_CHECKLIST.md](STAGING_CHECKLIST.md) |
| Fix a failing run, or release a change | [RUNBOOK.md](RUNBOOK.md) |
| Undo a mistake, restore or export data | [RECOVERY.md](RECOVERY.md) |
| Handle a leaked secret, or see what the bot protects against | [SECURITY.md](SECURITY.md) |
| Pass the bot to the next person | [HANDOFF.md](HANDOFF.md) |
| Know why it was built this way | [adr/](adr/) |

## What it does

**Events.** An officer creates an event, and the bot opens a post for it in a forum. The post has an overview with the club's steps as a checklist, and a button for each step still open:

```text
Checklist
✅ Budget Sheet: @Sam
⬜ Engage post: @Lee
⬜ Budget approved
⬜ Slides: nobody assigned
⬜ Food pickup: time not set, nobody assigned
[Engage post done] [Budget approved] [Slides done] [No slides needed]
```

**Tasks.** The officer assigns tasks, and the bot pings each person in the post:

```text
/task assign person:@Sam description:Book the room due:11/20

@Sam, you have a new task:
Book the room
Due 2026-11-20. Task 1a2b3c4d, given by @Alex.
[✅ Mark done]
```

**Task reminders.** The bot reminds the person 3 days before, 1 day before, on the due day and once when overdue. After a missed run, only the most urgent reminder goes out.

**Event reminders.** The same daily run also posts these in the event's post. E is the event's day:

| When | Who | Only if |
| --- | --- | --- |
| E−35 | Events Directors | Budget Sheet or Engage post is open with nobody on it |
| E−28 | The people on Budget Sheet or Engage post | It is not done |
| E−21 | Those people and Events Directors | It is not done |
| 7 days after Engage post is done | Marketing Committee | Engage picture is not added |
| E−7 | Marketing Committee | Always |
| E−7 | Events Directors | Nobody is on Slides, and Slides is still needed |
| E−7 | Events Directors | Food pickup has no time or nobody on it |
| Saturday before E | Marketing Committee | E is not a Saturday |
| E−2 and E−1 | The people on Slides | Slides is still open |
| E−2 and E | The people on Food pickup, with the time | Food pickup has a time and a person |
| E | Events Directors and Events Committee | Always |

Event reminders are never late. Each goes out on its day or not at all. Closed events get none.

**Your own list.** `/mytasks` shows a member their open tasks, steps and food pickups, privately.

The names, dates and IDs above are made up.

## Commands

Replies are private. Every command except `/ping` and `/setup` refuses until `/setup` has been run.

| Command | Who | What it does |
| --- | --- | --- |
| `/ping` | Any member | Checks that the bot answers. Needs no setup or database |
| `/mytasks` | Any member | Lists your open tasks, steps and food pickups |
| `/task done` | The assignee, or an officer | Marks a task done, as the Mark done button does |
| `/task assign` | Officer | Creates a task and pings the person |
| `/task edit` | Officer | Changes the description, due date or person |
| `/task delete` | Officer | Deletes a task, after a Confirm click |
| `/task reopen` | Officer | Reopens a done task |
| `/event create` | Officer | Creates an event and its post. `budget:` and `engage:` each put one person on that step |
| `/event link` | Officer | Makes the post you are in the home of an event |
| `/event status` | Officer | Shows an event and its tasks |
| `/event list` | Officer | Lists events in every managed forum |
| `/event assign`, `/event unassign` | Officer | Puts someone on a step and pings them, or takes them off |
| `/event pickup` | Officer | Sets the food pickup time |
| `/event undo` | Officer | Reopens a done step, or undoes No slides needed |
| `/event close` | Officer | Closes an event and stops its reminders. No command reopens it |
| `/event delete` | Officer | Deletes an event and its tasks, after a Confirm click |
| `/config` | Admin | Managed forums, reminders on or off, the five roles and the last 5 changes |
| `/setup` | Discord's Administrator permission | Chooses the five club roles, after a Confirm click |

Deletes are soft: [RECOVERY.md](RECOVERY.md#undoing-a-change) can undo them.

The step buttons on an event's overview:

| Button | Who | What happens |
| --- | --- | --- |
| **Budget Sheet done** | The people on it, or an officer | Pings Treasury Committee, once |
| **Engage post done** | The people on it, or an officer | Pings Marketing Committee, once. Then the Engage picture added step appears |
| **Budget approved** | Officer or Treasury Committee | Adds a note to the post, with no ping |
| **Engage picture added** | Officer or Marketing Committee | No ping |
| **Slides done** | The people on it, or an officer | No ping |
| **No slides needed** | Officer | No ping. Putting someone on Slides undoes it |

Food pickup has no button. It is done once it has a time and at least one person.

### Roles

`/setup` chooses five roles.

| Role | Gives |
| --- | --- |
| E-board | Officer and admin |
| Events Directors | Officer |
| Treasury Committee | Can approve budgets |
| Marketing Committee | Can mark Engage picture added |
| Events Committee | Nothing. It is pinged on the event's day |

- Discord's Administrator permission also counts as admin, and is the only way to use `/setup`.
- `/config` tells you to run `/setup` again if a role is missing. It shows an admin role that differs from E-board on its own line. That happens on a server set up before the E-board role existed.

[Record 4](adr/0004-role-based-permissions.md) has the reasons.

## How it works

```mermaid
flowchart LR
  member[Club member] -->|slash command or click| discord[Discord]
  discord -->|signed POST| relay["Web app: /api/discord/interactions"]
  relay -->|private address, internal secret| go[Go service: checks, then runs the command]
  cron[Vercel Cron, twice a day] -->|GET with secret| reminders["Go service: /api/cron/discord-reminders"]
  go --> db[(Neon Postgres)]
  reminders --> db
  go -->|managed forums only| discord
  reminders -->|managed forums only| discord
```

- **There is no always-on process.** The bot sees only what Discord sends it. It cannot react to messages, role changes or members leaving. [Record 2](adr/0002-http-interactions-on-serverless.md) explains why.
- **Discord waits 3 seconds.** So Go makes one database read, answers with a private "thinking" message, and finishes in a second request.
- **The bot is part of the website's Vercel project.** It has no project, website or database of its own. Its tables are in the schema `discord_bot` in the website's database.

| Path | Holds |
| --- | --- |
| `sites/web/src/server/discord-relay.ts` | The relay |
| `sites/backend/internal/bot/` | The bot: commands, reminders, permissions |
| `sites/backend/internal/db/bot/` | All its database access |
| `sites/backend/db/migrations/bot/` | Its tables, as migrations |
| `sites/backend/cmd/buzzctl/` | The tool that runs migrations and registers commands |

[go-backend.md](../go-backend.md) describes each package and the relay in detail.

## Change the bot

There is no local bot, because Discord needs a public HTTPS address. Tests stand in for Discord, and real runs happen on the deployment, in a private test server.

You need Git, Bash, curl, [Bun](https://bun.sh) at the version in the root `package.json`, and Go 1.21 or later, which fetches the exact version. On macOS or Linux, run these once from the repository root:

```sh
bun run gitleaks:install
bun run hooks:install
```

They install a check that stops a push containing a secret. [SECURITY.md](SECURITY.md#limits-of-the-pre-push-hook) lists what it misses.

Open pull requests into `dev`, as in the [developer guide](../developer-guide.md#your-first-change). A change that adds a migration has its own [release order](RUNBOOK.md#deploy-order).

### Tests and checks

Run the Go commands from `sites/backend`.

| Command | What it does | Needs |
| --- | --- | --- |
| `bun run check` (repository root) | Lint, types, format and every test in the repository | A disposable Postgres server in `TEST_DATABASE_URL`. Without it, the database tests are skipped |
| `go test -short ./internal/bot/...` | The bot's unit tests | Nothing |
| `go test -short ./tests/bot/...` | Tests of the exported API of `internal/bot/discord` and its `client` | Nothing |
| `go test ./internal/db/bot/...` | The database layer, as `bot_app`: grants, reads, writes and races | `TEST_DATABASE_URL`, as a superuser on a local Postgres 18 (17 or later). `BOT_APP_PASSWORD` sets `bot_app`'s password. A throwaway server gets a fixed one |
| `go test ./internal/bot/handlers -run TestRoutesGolden -update` | Rewrites `testdata/routes.golden.json`, the list of commands and button prefixes | Nothing |

- **Never point `TEST_DATABASE_URL` at a server that holds anything else.** The tests create roles on the whole server. They refuse a server that is not local.
- To run one test, name it: `go test ./internal/bot/handlers -run TestRoutesGolden`.
- CI runs all of this. Its `bot-db` job runs the database tests on every push to `main`, and on a pull request that changes the database code, the migrations or `buzzctl`.

To scan the whole history for secrets, as CI does, use a full clone:

```sh
test ! -e .gitleaksignore
.tools/gitleaks git . --config config/gitleaks/gitleaks.toml --redact --ignore-gitleaks-allow --no-banner --log-opts="--all -m --text --no-color"
```

### Add or change a command

1. Write the handler in `internal/bot/handlers`, and add its constructor to the list in `registry.go`.
2. Give each action a tier in `commandTiers` in `internal/bot/lib/permissions.go`. The router does not build while a route has no tier, and that turns the bot off.
3. Add or edit the command's entry in `cmd/buzzctl/testdata/commands.golden.json`. A test compares it with the code.
4. Run `go test ./internal/bot/handlers -run TestRoutesGolden -update`.
5. After the release, [register the commands](SETUP.md#7-invite-the-bot-and-register-commands) in each server. `go run ./cmd/buzzctl discord register --print` shows what would be sent, without sending it.

### Settings that break easily

- **The body.** Discord signs the exact bytes. Nothing, such as middleware, may read the request before the relay does.
- **`/internal/discord/*`.** It must never be in a public rewrite in `vercel.toml`.
- **The morning cron.** Its hour in `vercel.toml` must match `SlotStartHourUTC` in `internal/bot/reminders`. `TestBotCronDeploymentSettings` checks this, and the relay's time limit.
- **`CRON_SECRET`.** The bot shares it with the website's elections job.
