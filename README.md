# SASE at Georgia Tech

The chapter site, plus the member portal. Next.js 16, NextAuth, a Go backend over Connect,
Tailwind v4, and [Watermelon UI](https://ui.watermelon.sh) for components.

- **New to the code?** Start with [docs/developer-guide.md](docs/developer-guide.md): setup, a first change, releasing, and what to do when the site breaks.
- **Officer, no coding?** Use [docs/officer-handover.md](docs/officer-handover.md).

## Layout

Bun workspaces. Packages ship raw TypeScript and are compiled by whoever imports
them, which is why `sites/web/next.config.ts` lists them under `transpilePackages`.

```
packages/auth   @buzz/auth   NextAuth config and the auth() helper, the web app's one database pool, and the Drizzle mapping of the four Auth.js tables
packages/contract  @buzz/contract  the Connect API contract: .proto files, generated Go and TypeScript, the client (see docs/go-backend.md)
sites/web       @buzz/web    the Next.js app
sites/backend   @buzz/backend   the Go service: every Connect method, the Discord bot, the crons, the goose migrations and the MCP server for coding agents (see docs/go-backend.md)
```

Outside the workspaces:

```
tests/            root test suites by area: contract/ db/ web/ repo/, plus shared setup/ helpers/ mocks/
scripts/          build, smoke, uptime, gitleaks install, start-database.sh, fonts/
config/gitleaks/  secret-scan rules and the pinned gitleaks version
docs/             developer-guide.md, officer-handover.md, site-structure.md, go-backend.md, discord-bot/
.github/          CI workflows, Dependabot, CODEOWNERS, SECURITY.md
.githooks/        the pre-push secret scan
```

The files left at the root are the ones a tool only looks for there: `package.json`,
`bun.lock`, `bunfig.toml`, `turbo.json`, the two `tsconfig` files,
`prettier.config.ts` (editors find it by walking up), `.mcp.json`,
`AGENTS.md`/`CLAUDE.md`, `.env.example` (beside the `.env` every tool reads), and the
git and licence files.

Inside `sites/web/src`:

```
app/(marketing)/   the public site: nav and footer, prerendered
app/portal/        the member portal: its own layout, rendered per request
components/ui/     Watermelon UI primitives (shadcn registry)
components/site/   the editorial layer built on top of them
data/              chapter copy and constants, and the public pages' cached loaders
rpc/               the Connect client the portal calls Go with, and the browser proxy
server/            the Discord endpoint's relay
```

Run everything from the repo root, and spell out `bun run`: bare `bun test` and `bun build` are
Bun's own commands, not these scripts.

| Command | What it does |
| --- | --- |
| `bun run dev` | Starts the site |
| `bun run build` | Builds the web app |
| `bun run check` | Lint, types, format and tests, Go's included |
| `bun run test` | The web tests |
| `bun run db:migrate` | Applies the database migrations (needs Go) |
| `bun run ui:add @watermelon/<name>` | Adds a component to `components/ui` |

Bun runs every tool, so Node isn't needed. Linting is `bun lint`, with its rules under `[lint]` in
`bunfig.toml`; there is no eslint. Turborepo caches `check` and `typecheck`, so a second run with
no changes replays the logs. [AGENTS.md](AGENTS.md) has the remote cache and the rest of the detail.

The Discord bot is part of the Go service and has its own docs, starting at
[docs/discord-bot/README.md](docs/discord-bot/README.md). `bun run gitleaks:install` and
`bun run hooks:install` set up a scan that stops you pushing a secret.

Deploying on Vercel: one project, **Root Directory** at the repo root (empty), not
`sites/web`. `vercel.toml` declares two services, `frontend` (`sites/web`, Next on
Bun) and `backend` (`sites/backend`, Go), plus the crons and the rewrites: `/api/backend/*`
goes to Go and everything else to Next. The frontend installs and builds from the repo
root, so the workspace packages resolve normally, and `bunVersion` keeps its functions
on the Bun runtime. Go is otherwise private: Next reaches it over the `PRIVATE_API_URL`
binding. Services are a Vercel beta, so [docs/go-backend.md](docs/go-backend.md#p2-cutover)
has the Root Directory switch, the checks after a deploy and the rollback.

## TypeScript

TypeScript 7.1, targeting ES2026, everywhere. `bun run typecheck` uses
[tsrs](https://github.com/oxc-project/tsrs), a faster checker, and CI decides with
`bun run typecheck:tsc`. `postcss.config.js` is JavaScript because Next only reads that file as
JavaScript or JSON.

## Two halves

The public site (`/`, `/about`, `/programs`, `/events`, `/join`, `/board`, `/sponsors`,
`/contact`, `/discord`) never reads the session. A few pages read the database through
cached loaders in `src/data`: `/` and `/events` the event calendar (`chapter-events.ts`),
`/join` the open committee cycle, `/board` the published election's winners, `/{slug}` the
CMS pages, the announcement banner, and the text officers edit under Site content. They read the Go backend's tables with plain SQL
through the one pool of `@buzz/auth/db`, because no Connect method answers an anonymous
caller (every method needs MEMBER or more). With `DATABASE_URL` unset they render without
them, an empty calendar for one. The root layout mounts no client providers, so those
pages ship no React Query and no Connect client.

The member portal (`/portal/**`) is the dynamic half. It reads the session and the database
on every request, mounts the Connect client in each page that reads Go, and is excluded from search
indexing in two places (`robots.ts` and the portal layout's metadata).

```mermaid
flowchart LR
  visitor([Visitor]) --> public["Public site<br/>app/(marketing)"]
  member([Member / Admin]) --> portal["Member portal<br/>app/portal"]
  public --> cache["Cached public loaders<br/>src/data"]
  portal --> api["Route handlers<br/>app/api"]
  portal --> go["Go backend<br/>Connect"]
  api --> auth["@buzz/auth<br/>NextAuth"]
  api --> go
  auth <--> google[[Google OAuth]]
  go --> pg[(Postgres)]
  auth --> pool["@buzz/auth/db<br/>pg pool"]
  cache --> pool
  pool --> pg
```

Each part is broken down in [docs/site-structure.md](docs/site-structure.md).

## Version

The site is stamped with `MAJOR.MINOR.PATCH`, shown in the footer and returned with the commit SHA by `/api/health`. `MAJOR.MINOR` comes from `version` in `sites/web/package.json`; `PATCH` is the number of merges into `main` since that line last changed, and rolls into `MINOR` at 10 (`4.1.9`, then `4.2.0`). The whole repo shares that version: the MCP server reports it and every workspace `package.json` carries the same `X.Y.0` (`tests/repo/versions.test.ts` checks). Bump `MAJOR.MINOR` by hand in all of them for a release worth naming; patch moves on its own with every merge. Vercel clones shallow, so the build deepens the clone from the public repo to count, and a build with no git reports the `package.json` version as is.

| Version | Since | What changed |
| --- | --- | --- |
| 1.0 | 2026-08 | Public site launch |
| 2.0 | 2026-09 | Member portal: SASE KIN groups, semesters, committee cycles, officer elections, check-in |
| 2.1 | 2026-10 | Event RSVPs with calendar invites, officer turnout charts, Website Team page |
| 2.2 | 2026-10 | Portal sidebar, points rework, dino redesign |
| 2.3 | 2026-10 | /status uptime page, self-hosted fonts, Turborepo |
| 2.4 | 2026-11 | Bun and parallel CI |
| 2.5 | 2026-11 | Admin page builder |
| 3.0 | 2026-11-23 | Officer operations, Elections v2, Events v2, page builder v2 |
| 4.0 | 2026-12 | Go backend: Connect API, Go Discord bot, Go MCP |
| 4.3 | 2026-12 | Officer handover, content officers edit in the portal, ranked votes for positions with several seats, phone polish |

## Agent tooling

Coding agents start with [AGENTS.md](AGENTS.md), which `CLAUDE.md` imports. The repo also has an MCP
server, registered in `.mcp.json`, that looks up methods, tables, routes and migrations, and reports
the deploy status. [docs/go-backend.md](docs/go-backend.md) has the details.

## Setup

[docs/developer-guide.md](docs/developer-guide.md) has the steps. The public site needs no
environment: without a database the calendar is empty. The portal needs the variables in
`.env.example`, in a `.env` at the repo root, which `sites/web/next.config.ts` loads.

### Running the tests

`bun run test` runs `test:node` (`*.test.ts`), then `test:dom` (`*.test.tsx`, with a simulated
browser). The Go tests run through `bun run check`.

Tests that need a database read `TEST_DATABASE_URL`, never `.env`, and skip when it is unset. They
refuse any address that is not a local Postgres. Use a server you can throw away, because the Go tests
create roles on the whole server. `./scripts/start-database.sh` starts one in Docker.

```
export TEST_DATABASE_URL=postgres://postgres:<password>@localhost:5432/buzz
export DATABASE_URL=$TEST_DATABASE_URL
bun run db:migrate
bun run check
```

### Google OAuth redirect URIs

Google only needs the production callback. `AUTH_REDIRECT_PROXY_URL` sends
every other origin (localhost, and a Vercel preview that shares production's
`AUTH_SECRET`) through it, which is what stops `redirect_uri_mismatch`. On Vercel it is derived from the production domain
(`SITE_URL`, below); locally you set it.

```
Authorized JavaScript origins
  <production origin>

Authorized redirect URIs
  <production origin>/api/auth/callback/google
```

Production sends a Google code back only to an origin it knows
(`packages/auth/src/proxy-guard.ts`): itself, `http://localhost` or
`http://127.0.0.1` on any port, and the exact origins listed in
`AUTH_PROXY_ALLOWED_ORIGINS` (comma separated), such as a second production
domain. A sign-in that names any other origin, or whose state cannot be read,
lands on the Auth.js "AccessDenied" page. No Vercel host is allowed by pattern,
because a team's generated hosts cannot be told apart from another project's.

Signing in on a Vercel preview through this proxy needs the preview to share
production's `AUTH_SECRET`, which this repo advises against: anyone who can push
a branch can read it from the build and forge sign-in state. An owner who
accepts that risk lists only an immutable deployment URL
(`https://buzz-<hash>-sasegt.vercel.app`) in `AUTH_PROXY_ALLOWED_ORIGINS`, never
a `-git-` branch URL, which serves whatever was last pushed to that branch, and
removes the entry when done. Production also forwards a code only to the sender's
own callback URL (`<origin>/api/auth/callback/google`), never to another path.

### Vercel

Project settings → Environment Variables, for Production and Preview:

```
DATABASE_URL         the same Postgres, or a separate one for previews
AUTH_SECRET          a value of its own on Preview. Do not reuse production's (see Google OAuth redirect URIs): anyone who can read it on Preview can forge sign-in state, and production refuses a state sealed with another secret
AUTH_GOOGLE_ID
AUTH_GOOGLE_SECRET
```

The public origin is `SITE_URL`: canonical URLs, the sitemap, QR codes, links in
emails and Discord posts, and the Auth.js redirect proxy (`${SITE_URL}/api/auth`)
all start with it. Set nothing: on Vercel it is the project's production domain
(`VERCEL_PROJECT_PRODUCTION_URL`, so a preview names production too, which is what
keeps Google's one callback working), and in dev `http://localhost:3000`. Set
`SITE_URL` only if that domain is the wrong one. A build on Vercel with neither
fails rather than print localhost. `/status` reads `NEXT_PUBLIC_UPTIME_URL`, which
defaults to the `uptime-data` branch of the repository Vercel built from
(`VERCEL_GIT_REPO_OWNER`, `VERCEL_GIT_REPO_SLUG`). CI's deploy job and the uptime
workflow read the repository variable `SITE_URL`.

The Discord bot runs in this project too, as the Go service. In Production only, the
Go service also reads `DISCORD_APP_ID`, `DISCORD_PUBLIC_KEY`, `DISCORD_BOT_TOKEN`,
`ALLOWED_GUILD_IDS`, `DISCORD_BOT_DATABASE_URL` (its own `bot_app` role, not
`DATABASE_URL`) and `CRON_SECRET`. [SETUP.md](docs/discord-bot/SETUP.md) step 5 has
them. The web app reads one of them, `DISCORD_PUBLIC_KEY`, per request in
`/api/discord/interactions` (never through `src/env.ts`), and needs none of
`DISCORD_APP_ID`, `ALLOWED_GUILD_IDS`, `DISCORD_BOT_TOKEN`,
`DISCORD_BOT_DATABASE_URL`, `RESEND_API_KEY`, `MAIL_FROM`, `GMAIL_USER`,
`GMAIL_APP_PASSWORD`, `MAIL_REPLY_TO` or `NOTIFY_DISCORD_WEBHOOK_URL`: only the Go
service reads those.

Locally, set `AUTH_REDIRECT_PROXY_URL=<production origin>/api/auth`. Google only
has the production callback registered; Auth.js then sends every other origin
through that URI and bounces back after Google returns. On Vercel there is
nothing to set: `@buzz/auth` derives the same value from `SITE_URL`.
`AUTH_SECRET` must be the same on the machine that starts sign-in and on
production, or the bounce-back fails.

The backend service's production build applies the goose migrations
(`buzzctl migrate up buzz`) before it builds the Go server; the Next build does
not migrate, and a preview never does, because previews share the production
database. `AUTH_SECRET` must be at least 32 characters on
production. A missing portal variable there fails the build rather than
shipping a broken sign-in.

## When something breaks

`GET /api/health` answers `200` with `{"status":"ok"}` when the database is
reachable and `503` when it is not. It is unauthenticated, so it says nothing
beyond that.

`/status` shows whether the site is up, 24-hour response times per feature,
and daily uptime over 90 days; clicking a day lists its failed checks. The
`Uptime` workflow (`scripts/uptime.mjs`) checks `/about` and `/portal/signin`
every ten minutes, timing to the first byte, and force-pushes the result as
`uptime.json` to the `uptime-data` branch; the page fetches that file in the
browser. Neither wakes the database or a function: both pages are
prerendered and served from the CDN. Don't add `/api/health`, the home
page or `/events`, which would. A failed probe fails the workflow run, which
GitHub emails to the repo's watchers.

Everything a failed call to the Go backend does is logged by the Go service as one
JSON line on stdout, which means Vercel → the deployment → **Runtime Logs**. Filter
on `"event":"rpc.error"`. `level` is `warn` when the API refuses a
request (`permission_denied`, `unauthenticated`, `invalid_argument`, `not_found`,
`failed_precondition`, `resource_exhausted`, `already_exists`, `aborted`): a member
hitting an officer method, a wrong or revoked check-in code, a rate limit. It is `info` for
a call whose caller went away in its first 5 seconds (`canceled`, a member who
navigated off the page mid-request), which is no fault. It is `error` for anything
else, and a real fault. That includes a `canceled` call that had run longer than
5 seconds: the web stops waiting at 15 s and its timer starts before Go's, so a
call that is too slow usually arrives as a late `canceled`, not as
`deadline_exceeded`, which is `error` too. `path` is the method, such as
`buzz.v1.EventService/CheckIn`, `code` is the Connect code, and `userId` is the
member that called it, so an officer reporting "the scanner did nothing" is
findable without reproducing it. An `error` line holds the underlying error in
`message`, which the caller never sees (they get "Internal server error."). A
panic adds a `stack`.

## Promoting officers

A super admin promotes or demotes anyone from their page under
`/portal/admin/members`. An officer cannot change roles. The role rides on the
database session, so a change takes effect on their next request.

The first super admin on a fresh database is a `role` edit in SQL (`psql` on the database). After that, the roster is the only way. You cannot
change your own role, so another super admin has to step you down.

After an election, `/portal/admin/handover` (super admins only) lists who has access, flags who to review and lists the winners who do not
have access yet. The yearly checklist for officers is [docs/officer-handover.md](docs/officer-handover.md).

A member can remove their own account from Settings, and a super admin from the member's page. Check-ins, points and election records stay
without a name; the rest is deleted.

## How points work

An event carries a `pointsValue`. Checking in stamps that number onto the attendance row as
`pointsEarned` and never recomputes it. Officers and members earn the same amount. Re-pricing
an event later therefore changes what future attendance is worth and leaves everybody's
existing total exactly where it was. A free event (`pointsValue` 0) pays nothing.

Archived events count for nothing: not in anyone's total, event count, "member since", tier,
the leaderboard, the roster and its CSV, a member's detail page, or voting eligibility. That
is a read-time filter, not a data change, so restoring an event brings its points back.
Stamps written while it was archived are not recomputed. Officers still see an archived
event's own attendance list on its page.

A member's total is one aggregate query over their own check-ins. Tiers are derived from
that total at render time. They live in `src/data/portal.ts` and changing them needs no
migration.

The dashboard leaderboard ranks members by that same total, with ranks from SQL `rank()` (members
tied on points share a place), shaped by `shapeLeaderboard` in
`sites/backend/internal/rpc/member/board.go`. It shows names and totals only, never an
email, an id or a photo. A member can hide their name
(`buzz_leaderboard_preference`): they keep their rank and show as anonymous.

## SASE KIN

Members sign up at `/portal/mentorship` as a mentor or mentee, then join an open kin group
themselves. Officers create groups at `/portal/admin/mentorship`, can make one invite-only,
cap its seats, place anyone in any group, and award KIN points to one member or a whole group
after a meeting. KIN points are a separate ledger from event points.

Terms come from `sites/web/src/lib/terms.ts` and the Go service's `internal/terms` (Atlanta time): the school year is `2026-2027`
and rolls over July 25th; semesters are `fall-2026` (July 25th to December) and `spring-2027` (January to July 24th).
Everything reads the term from today's date, so nothing has to be switched by hand.

Groups are per **semester**: each Fall and Spring gets a new set, and a member's seat lives in
`buzz_kin_membership`, keyed on `(userId, semester)`. The signup (role, note) and KIN points are
per **school year**, keyed on `(userId, year)`, so points carry from Fall into Spring and reset
on July 25th. Each seat also tracks the points earned with that group, which is what group
standings sum. Officers browse past semesters read-only from the semester picker.

## Committee recruiting

One recruiting cycle per semester, stored in `buzz_committee_cycle` with the semester id.
Officers open this semester's cycle at `/portal/admin/committees` and choose the close date;
they can move the date or close early. While a cycle is open, `/join` and the member dashboard
advertise it and `/portal/committees` accepts applications. No code change is needed each
semester.

## Officer elections

Yearly, at `/portal/elections` (members) and `/portal/admin/elections` (officers). An officer
creates the election with its positions and moves it through the phases, or schedules when voting
opens and closes:

1. **Nominating**: members run for a position with a short statement; officers approve or reject.
2. **Voting**: approved candidates only. A member can vote if they have at least one check-in
   this school year at an event that is not archived. Each member votes once per position.
   Where several people win a position, voters rank up to that many and the choices count as points.
3. **Closed**: officers see the counts.
4. **Published**: members see the counts too.

Ballots are secret: no endpoint returns who voted for whom.

## The roster

`/portal/admin/members` is the officers' view of everyone who has ever signed in, searchable
by name or email, sortable by points, name or last check-in, and paged 25 at a time.
`/portal/admin/members/<id>` is one member: their totals, their tier, and every check-in with
the points it earned and whether it was scanned or added by hand. Check-ins at archived
events are left out of all of it. Both are officer methods (`access` in the contract), so
a member holding another member's id is refused, and `TestMethodsAreGuardedByTheirAccessOption`
and `internal/rpc/access.golden` fail if that gate is ever downgraded.

The roster exports to CSV. It exports every matching member, not the 25 on screen, which is
why it is a separate method. This export and the per-event attendance both go through `src/app/portal/_lib/csv.ts`, which neutralises
leading `=`, `+`, `-`, `@`, tab and CR so a member's own display name cannot execute as a
formula when an officer opens the file. Use it for any new export.

`/portal/admin` opens with the chapter's figures: members and how many have ever checked in,
check-ins in total and over the last 30 days, past and upcoming event counts, average
attendance per past event, and what is on next. Archived events are excluded from all of
them. Every figure is counted in SQL against one
clock reading, so no two can disagree about where "now" is.

## Check-in codes

Each event gets an eight-character key drawn from an alphabet with no `I`, `L`, `O`, `U`,
`0` or `1`. Members never type it: `/portal/check-in` opens the camera and reads the QR
code off the screen at the front of the room. That code is the key followed by an
eight-character MAC made from `AUTH_SECRET`, so the key alone admits nobody, and it never
changes over time: it stays the same until an officer revokes it, which draws a new key.

The code is a bearer credential: anyone holding it can check in, so no member-facing query
selects the key, and revoking it (officer tools, per event) kills a photographed slide
immediately.

A member whose camera is blocked has two ways through that do not involve typing: point the
phone's own camera at the QR, which opens the page with the code already in the URL, or ask
an officer to add them by hand.
