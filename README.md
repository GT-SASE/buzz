# SASE at Georgia Tech

The chapter website and member portal: [buzzsase.vercel.app](https://buzzsase.vercel.app)

- Officers: [docs/officer-handover.md](docs/officer-handover.md). No coding needed.
- Developers: [docs/developer-guide.md](docs/developer-guide.md) covers setup, a first change, releases and outages.

## How it fits together

```mermaid
flowchart LR
  visitor([Visitor]) --> public["Public site<br/>app/(marketing)"]
  member([Member or officer]) --> portal["Member portal<br/>app/portal"]
  public --> cache["Cached loaders<br/>src/data"]
  portal --> go["Go backend"]
  portal --> auth["Sign-in<br/>@buzz/auth"]
  auth <--> google[[Google]]
  cache --> pg[(Postgres)]
  auth --> pg
  go --> pg
```

- The public site is cached and does not know who is signed in.
- The portal needs a session. Apart from sign-in, it reads and saves through the Go backend.
- Browsers reach the backend through the website, except for [a few addresses](AGENTS.md#paths-that-go-straight-to-go).

| Folder | Contents |
| --- | --- |
| `sites/web` | Next.js app |
| `sites/backend` | Go API, Discord bot, scheduled jobs, migrations |
| `packages/auth` | Sign-in and the web app's database connection |
| `packages/contract` | API definitions (`.proto`) and generated code |
| `tests`, `scripts`, `docs`, `config`, `.github` | Tests, scripts, docs, secret-scan rules, CI |

More diagrams: [docs/site-structure.md](docs/site-structure.md).

## Commands

Run from the repo root. Always type `bun run`: `bun test` and `bun build` do something else.

| Command | Does |
| --- | --- |
| `bun run dev` | Starts the site |
| `bun run build` | Builds the web app |
| `bun run check` | Lint, types, format and all tests |
| `bun run test` | Web tests |
| `bun run db:migrate` | Database migrations (needs Go) |
| `bun run ui:add @watermelon/<name>` | Adds a [Watermelon UI](https://ui.watermelon.sh) component |
| `bun run gitleaks:install`, then `bun run hooks:install` | Blocks pushes that contain a secret |

## Officers and roles

- Roles are member, officer and super admin. Only a super admin can change a role, and never their own.
- Change a role from the person's page under `/portal/admin/members`. It applies on their next request.
- `/portal/admin/handover` shows who has access and which winners still need it.
- A new database needs its first super admin [set with SQL](docs/developer-guide.md#run-the-portal-on-your-computer).

## Members

- Anyone with a Google account can join, free.
- Officers can search, sort and export the list. New CSV exports must use `sites/web/src/app/portal/_lib/csv.ts`, which stops names from running as spreadsheet formulas.
- Members can delete their account in Settings, and super admins can delete one from the member's page. Check-ins, points and election records stay, without the name.

## Points

- A check-in earns the points the event has at that moment. Changing the event later does not change them.
- Archiving an event removes its points everywhere. Restoring it brings them back.
- Members who hide their name keep their place on the leaderboard.
- Members can rate an event they attended, from its start until 14 days after. Officers see ratings, without names, once there are three.
- Tiers are in `sites/web/src/data/portal.ts`.

## Check-in codes

- Members scan the event's QR code with their camera or at `/portal/check-in`. Officers can also add someone by hand.
- **Anyone with the code can check in**, so no member page or API may return it. If a photo of it gets shared, revoke the code to get a new one.
- Changing `AUTH_SECRET` changes every code.

## SASE KIN

- Members sign up as a mentor or mentee at `/portal/mentorship`, then join a group. Officers run it at `/portal/admin/mentorship`.
- Groups last one semester. Sign-ups and KIN points last the school year. KIN points are separate from event points.
- Fall and the school year start July 25, and spring starts January 1, Atlanta time. Nobody has to switch it. The dates are in `sites/web/src/lib/terms.ts` and `sites/backend/internal/terms`: change both.

## Committees

Officers open applications once a semester at `/portal/admin/committees` and pick a closing date. Members apply at `/portal/committees`.

## Elections

Officers run elections at `/portal/admin/elections`, and members use `/portal/elections`.

1. **Nominating:** members run, and officers approve or reject them.
2. **Voting:** anyone with a check-in this school year votes once per position.
3. **Closed:** officers see the counts.
4. **Published:** members see the counts, and winners go on the board page.

If several people win a position, voters rank them. With 3 winners, choices are worth 3, 2 and 1 points. See [ties and special elections](docs/officer-handover.md#positions-more-than-one-person-wins).

Ballots are secret. Nothing on the site returns who voted for whom.

## Running the tests

Every pull request runs them. To run them yourself:

```
export TEST_DATABASE_URL=postgres://postgres:<password>@localhost:5432/buzz
export DATABASE_URL=$TEST_DATABASE_URL
bun run db:migrate
bun run check
```

Use a Postgres server you can throw away, because the Go tests create roles on it. `./scripts/start-database.sh` starts one in Docker. Without `TEST_DATABASE_URL` the database tests are skipped, and an address that is not local is refused.

## Google sign-in

The Google client needs this origin and this redirect address:

```
<production origin>
<production origin>/api/auth/callback/google
```

Use [your own Google client](docs/developer-guide.md#run-the-portal-on-your-computer) on your computer. Do not copy production's `AUTH_SECRET`: anyone who has it can forge sign-ins.

Leave `AUTH_PROXY_ALLOWED_ORIGINS` empty unless the site gets a second domain.

## Vercel

One project, with **Root Directory** at the repo root and its setup in `vercel.toml`. Only `main` deploys. Migrations run before the new version goes live.

Production needs these variables. `.env.example` explains each one.

| Variable | For |
| --- | --- |
| `DATABASE_URL` | Database |
| `AUTH_SECRET` | Sign-in and check-in codes, at least 32 characters |
| `AUTH_GOOGLE_ID`, `AUTH_GOOGLE_SECRET` | Google sign-in |
| `BACKEND_INTERNAL_SECRET` | Website to backend calls, at least 32 characters |
| `CRON_SECRET` | Scheduled elections and bot reminders |
| `RESEND_API_KEY` and `MAIL_FROM`, or `GMAIL_USER` and `GMAIL_APP_PASSWORD` | Email |
| `NOTIFY_DISCORD_WEBHOOK_URL` | Event and election posts |
| `DISCORD_*`, `ALLOWED_GUILD_IDS` | The bot: step 5 of [SETUP.md](docs/discord-bot/SETUP.md) |

If a sign-in or database variable is missing, the build fails and the old version stays up.

Set `SITE_URL` only if links should use another domain. The deploy check and the uptime workflow use a GitHub repository variable with the same name.

## When something breaks

Follow the [developer guide](docs/developer-guide.md#when-the-live-site-breaks). Places to look:

- `/status`: uptime for the last 90 days. Do not add `/`, `/events` or `/api/health` to its checks, because they keep the database awake.
- `/api/health`: `200` if the database is reachable, `503` if not.
- Runtime Logs in Vercel: search for `rpc.error`. Each failed call has one line.

| Field | Meaning |
| --- | --- |
| `level` | `error` is a fault, `warn` a refused request, `info` someone leaving the page |
| `path` | The method, such as `buzz.v1.EventService/CheckIn` |
| `userId` | Who called it |
| `message` | What went wrong |

`canceled` at `error` level means the backend was too slow.

## Version

The footer shows the version. Each merge into `main` adds 0.0.1, and 4.1.9 is followed by 4.2.0. To name a release, set `version` in every workspace's `package.json` and add a row here.

| Version | Since | Change |
| --- | --- | --- |
| 4.4 | 2026-12-26 | New portal layout |
| 4.3 | 2026-12 | Officer handover, site content editing, ranked votes |
| 4.0 | 2026-12 | Go backend and Discord bot |
| 3.0 | 2026-11-23 | Rebuilt officer tools, elections, events and page builder |
| 2.5 | 2026-11 | Page builder |
| 2.4 | 2026-11 | Bun |
| 2.3 | 2026-10 | Status page |
| 2.2 | 2026-10 | Portal sidebar, dino redesign |
| 2.1 | 2026-10 | RSVPs, turnout charts, Website Team page |
| 2.0 | 2026-09 | Member portal |
| 1.0 | 2026-08 | Public site |
