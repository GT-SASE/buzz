# SASE at Georgia Tech

The chapter's website and member portal, live at [buzzsase.vercel.app](https://buzzsase.vercel.app). It uses Next.js, NextAuth, a Go backend, Postgres, Tailwind and [Watermelon UI](https://ui.watermelon.sh).

- **New to the code?** Start with [docs/developer-guide.md](docs/developer-guide.md): setup, a first change, releasing, and what to do when the site breaks.
- **Officer, no coding?** Use [docs/officer-handover.md](docs/officer-handover.md).

This page covers how each feature behaves and how the site is configured.

- [How it fits together](#how-it-fits-together)
- [Commands](#commands)
- Features: [officers](#officers-and-roles), [members](#members), [points](#points), [check-in codes](#check-in-codes), [SASE KIN](#sase-kin), [committees](#committees), [elections](#elections)
- Running it: [tests](#running-the-tests), [Google sign-in](#google-sign-in), [Vercel](#vercel), [when something breaks](#when-something-breaks), [version](#version)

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

- **The public site** is built ahead of time and never reads who is signed in. A few pages show data (events, the board, open committees, the banner, text officers edit) through cached loaders.
- **The member portal** is rendered on each request and needs a session. It reads and saves everything through the Go backend, except sign-in.
- **The Go backend** is private. Browsers reach it through the website, apart from a few addresses listed in [AGENTS.md](AGENTS.md#paths-that-go-straight-to-go).

| Folder | What is there |
| --- | --- |
| `sites/web` | The Next.js app |
| `sites/backend` | The Go service: the portal's API, the Discord bot, scheduled jobs, database migrations |
| `packages/auth` | Sign-in and the web app's database connection |
| `packages/contract` | The API between the two, as `.proto` files and generated code |
| `tests`, `scripts`, `docs`, `config`, `.github` | Tests, build scripts, docs, secret-scan rules, CI |

[docs/site-structure.md](docs/site-structure.md) has a diagram of each part.

## Commands

Run them from the repo root. Spell out `bun run`: bare `bun test` and `bun build` are Bun's own commands, not these scripts.

| Command | What it does |
| --- | --- |
| `bun run dev` | Starts the site |
| `bun run build` | Builds the web app |
| `bun run check` | Lint, types, format and tests, Go's included |
| `bun run test` | The web tests |
| `bun run db:migrate` | Applies the database migrations (needs Go) |
| `bun run ui:add @watermelon/<name>` | Adds a Watermelon UI component |
| `bun run gitleaks:install`, then `bun run hooks:install` | Sets up a scan that stops you pushing a secret |

## Officers and roles

There are three roles: member, officer and super admin.

- A super admin changes anyone's role from their page under `/portal/admin/members`. Officers cannot change roles, and nobody can change their own.
- A change takes effect on that person's next request.
- `/portal/admin/handover` (super admins only) lists who has access, who to review after an election, and which winners have no access yet.
- On a new database, make the first super admin with SQL. The [developer guide](docs/developer-guide.md#run-the-portal-on-your-computer) has the statement.

Every backend method says which role may call it, and Go checks that. `access.golden` fails a test if a method's level changes.

## Members

Anyone with a Google account can sign in and become a member. Membership is free.

- `/portal/admin/members` lists everyone who has signed in. Officers can search by name or email and sort by points, name or last check-in.
- A member's page shows their totals and every check-in, and whether it was scanned or added by hand.
- The list exports to CSV, with every match and not only the page on screen. All exports go through `sites/web/src/app/portal/_lib/csv.ts`, which stops a member's name from running as a spreadsheet formula. Use it for any new export.
- A member can remove their own account in Settings, and a super admin can remove one from the member's page. Check-ins, points and election records stay without a name. The rest is deleted.

## Points

- Each event has a point value. Checking in records that value for the member, and it never changes afterwards. Changing an event's value affects only later check-ins.
- Officers and members earn the same.
- A member who checked in can rate the event 1 to 5, with a comment, from its start until 14 days after. Officers see the results on the event's attendance page, without names, from the third answer.
- An archived event counts for nothing: totals, tiers, the leaderboard, exports and voting eligibility all leave it out. Restoring it brings the points back.
- Tiers are worked out from the total. They are in `sites/web/src/data/portal.ts`.
- On the leaderboard, members with equal points share a place. It shows names and totals only. A member can hide their name and keep their rank.

## Check-in codes

- Each event has a QR code, shown on the event's present screen. Members scan it at `/portal/check-in` or with their phone's camera. If neither works, an officer adds them by hand.
- The code stays the same until an officer revokes it, which makes a new one.
- **Anyone who has the code can check in.** No page or API for members may return it. If someone shares a photo of the slide, revoke the code.
- The code includes a signature made from `AUTH_SECRET`, so changing that secret changes every code.

## SASE KIN

- Members sign up at `/portal/mentorship` as a mentor or mentee, then join an open group.
- Officers manage groups at `/portal/admin/mentorship`: invite-only groups, seat limits, placing people, and giving points to a member or a whole group. KIN points are separate from event points.
- Groups belong to one **semester**. Sign-ups and KIN points belong to the **school year**, so points carry from fall into spring.

Semesters and school years follow Atlanta time and change by themselves. Fall and the new school year start on July 25, and spring starts on January 1. The dates are in `sites/web/src/lib/terms.ts` and `sites/backend/internal/terms`.

## Committees

Each semester has one recruiting cycle. Officers open it at `/portal/admin/committees` and choose the closing date, which they can move. While it is open, `/join` and the portal home advertise it, and members apply at `/portal/committees`.

## Elections

Members use `/portal/elections` and officers use `/portal/admin/elections`. An officer creates the election and its positions, then moves it through these phases or schedules when voting opens and closes:

1. **Nominating:** members run with a short statement, and officers approve or reject them.
2. **Voting:** a member can vote if they checked in to at least one event this school year. They vote once per position.
3. **Closed:** officers see the counts.
4. **Published:** members see the counts, and the board page shows the winners.

Where several people win one position, voters rank up to that many people and each choice is worth points. With 3 winners, a first choice is worth 3 points, a second 2 and a third 1. [docs/officer-handover.md](docs/officer-handover.md#positions-more-than-one-person-wins) explains ties and what the board still has to confirm.

Ballots are secret. Nothing in the site returns who voted for whom.

## Running the tests

CI runs every test on a pull request. To run them yourself:

```
export TEST_DATABASE_URL=postgres://postgres:<password>@localhost:5432/buzz
export DATABASE_URL=$TEST_DATABASE_URL
bun run db:migrate
bun run check
```

- `./scripts/start-database.sh` starts a Postgres in Docker.
- Use a server you can throw away. The Go tests create roles on the whole server.
- Tests never read `.env`. They skip the database tests when `TEST_DATABASE_URL` is unset, and refuse an address that is not local.

## Google sign-in

Google is the only way to sign in. The chapter's Google client needs one origin and one redirect address:

```
<production origin>
<production origin>/api/auth/callback/google
```

Production passes a sign-in back only to itself, to `localhost` and to the exact addresses in `AUTH_PROXY_ALLOWED_ORIGINS`. Leave that variable empty unless the site gets a second domain. `packages/auth/src/proxy-guard.ts` does the check.

**On your own computer**, use your own Google client, as the [developer guide](docs/developer-guide.md#run-the-portal-on-your-computer) describes. The other way is to set `AUTH_REDIRECT_PROXY_URL=<production origin>/api/auth` and go through production. That needs production's `AUTH_SECRET` on your computer, and anyone who has that secret can forge sign-ins, so avoid it.

## Vercel

One project, with **Root Directory** at the repo root. `vercel.toml` declares two services, the web app and the backend, plus the scheduled jobs and the rewrites. Only `main` deploys. The backend's build applies database migrations before the new version goes live.

Set these for production. `.env.example` explains each one.

| Variable | Needed for |
| --- | --- |
| `DATABASE_URL` | The database |
| `AUTH_SECRET` | Sign-in and check-in codes. At least 32 characters |
| `AUTH_GOOGLE_ID`, `AUTH_GOOGLE_SECRET` | Google sign-in |
| `BACKEND_INTERNAL_SECRET` | The website's calls to the backend. At least 32 characters |
| `CRON_SECRET` | Scheduled elections and bot reminders |
| `RESEND_API_KEY` and `MAIL_FROM`, or `GMAIL_USER` and `GMAIL_APP_PASSWORD` | Email |
| `NOTIFY_DISCORD_WEBHOOK_URL` | Posts about events and elections |
| The `DISCORD_*` settings and `ALLOWED_GUILD_IDS` | The bot. See step 5 of [SETUP.md](docs/discord-bot/SETUP.md) |

- A missing sign-in or database variable fails the build, and the old version stays live.
- The site's address comes from Vercel. Set `SITE_URL` only if links should use a different domain. The deploy check and the uptime workflow read a GitHub repository variable, also called `SITE_URL`.
- If Preview ever has its own values, give it its own `AUTH_SECRET`.

## When something breaks

The [developer guide](docs/developer-guide.md#when-the-live-site-breaks) has the steps. This is what each source tells you.

**`/status`** shows whether the site is up, response times and 90 days of history. The `Uptime` workflow loads `/about` and `/portal/signin` every ten minutes and saves the result to the `uptime-data` branch. Do not add `/`, `/events` or `/api/health` to it, because they would keep the database awake.

**`/api/health`** answers `200` when the database is reachable and `503` when it is not.

**Runtime Logs**, on the deployment in Vercel, have one line per failed backend call. Search for `rpc.error`.

| Field | Meaning |
| --- | --- |
| `level` | `error` is a real fault. `warn` is a refused request, such as a wrong check-in code. `info` is someone leaving the page |
| `path` | The method, such as `buzz.v1.EventService/CheckIn` |
| `userId` | Who called it, so you can find one person's problem |
| `message` | What went wrong. Members never see it |

A `canceled` call at `error` level means the backend took too long to answer.

## Version

The footer shows `MAJOR.MINOR.PATCH`. `PATCH` goes up with each merge into `main` and rolls into `MINOR` at 10, so 4.1.9 is followed by 4.2.0. For a release worth naming, change `version` in every workspace's `package.json` and add a row here.

| Version | Since | What changed |
| --- | --- | --- |
| 1.0 | 2026-08 | Public site launch |
| 2.0 | 2026-09 | Member portal: SASE KIN groups, semesters, committee cycles, officer elections, check-in |
| 2.1 | 2026-10 | Event RSVPs with calendar invites, officer turnout charts, Website Team page |
| 2.2 | 2026-10 | Portal sidebar, points rework, dino redesign |
| 2.3 | 2026-10 | Status page, self-hosted fonts, Turborepo |
| 2.4 | 2026-11 | Bun and parallel CI |
| 2.5 | 2026-11 | Admin page builder |
| 3.0 | 2026-11-23 | New versions of officer tools, elections, events and the page builder |
| 4.0 | 2026-12 | Go backend and Go Discord bot |
| 4.4 | 2026-12-26 | New member and officer portal layout |
| 4.3 | 2026-12 | Officer handover, content officers edit in the portal, ranked votes for positions with several winners, phone polish |
