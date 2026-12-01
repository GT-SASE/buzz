# AGENTS.md

Guide for coding agents working on buzz, the GT SASE chapter site plus member portal.
Bun monorepo: Next.js 16, NextAuth, tRPC, Drizzle on Postgres. README.md has the full
narrative and `docs/site-structure.md` has diagrams. This file is the short, verified version.

## MCP server

`.mcp.json` registers a stdio MCP server, the Go `sites/backend/cmd/buzz-mcp`, run from the repo root with `go run -C sites/backend ./cmd/buzz-mcp` (or `bun run --cwd sites/backend mcp`). It derives everything from the source at call time (the generated contract, the goose migrations, the web app's route folders, the Go bot's command registry), so prefer it over trusting any list in prose, including this file. This file is the resource `buzz://AGENTS.md`. The first start compiles it (a minute on a cold build cache, about 2 s after); if your client gives up sooner, run `go build -C sites/backend ./cmd/buzz-mcp` once first. The TypeScript server stays in `packages/mcp` for rollback (`bun packages/mcp/src/index.ts`): put `{"mcpServers":{"buzz":{"type":"stdio","command":"bun","args":["packages/mcp/src/index.ts"]}}}` back in `.mcp.json`.

- `buzz_find [q] [in=rpc|table|route|cmd|migration] [page]` no args: counts. Else a line per hit whose name contains `q`, 50 a page; an exact name or a single hit returns detail (rpc: access, `.proto` file:line; table: columns, keys, indexes, dump file:line; route: file; cmd: subcommands, options; migration: path). An rpc is a Connect method named `service.method` (`audit.log`), with no query or mutation; tables are buzz's and the bot's, read from the baseline migrations `sites/backend/db/migrations/{buzz,bot}/00001_baseline.sql`, so no database boots
- `buzz_check tasks=[lint|typecheck|format|test|typecheck:tsc|bot:test|bot:test:db|bot:test:db:concurrency] [force]` runs turbo; `PASS` or the failing lines. `test`, `bot:test` and `bot:test:db` are refused unless the server env has `TEST_DATABASE_URL` on a local scratch DB (read as `internal/testdb.Guard` reads it, and never the database of the repo `.env`); `bot:test:db:concurrency` also needs `CONCURRENCY_DATABASE_URL` passing the same guard. The child gets no database URL of the host and no credential, and its process tree ends with it
- `buzz_status` site version, workspaces off that version, main's Vercel status (a failed project is named) and latest CI conclusion (Vercel success alone is not enough), live footer version

`packages/mcp/budget.txt` caps tools/list and each typical response in bytes, and `TestBudget` in `sites/backend/cmd/buzz-mcp` fails over a cap (so does `tests/mcp/mcp-budget.test.ts` for the TypeScript server). Keep descriptions to one line and output terse; raising a cap is a deliberate edit.

## Layout

```
packages/api/src/root.ts        appRouter; every router must be added here by hand
packages/api/src/routers/*.ts   tRPC routers (chapter committee election event member mentorship page resume)
packages/api/src/trpc.ts        context and procedure builders (protected, admin, superAdmin); `backendMiddleware` runs first on every procedure
packages/api/src/backend/       the facade to the Go backend: `routing.ts` (the `GO` and `SHADOW` lists, `BUZZ_FORCE_TS`, and `ROUTE_CALLS`, what the upload routes ask of Go), `forward.ts`, `route.ts` (what those routes call it with), `legacy.ts`, `diff.ts`; shadow mode writes `buzz_parity_diff`; see `docs/go-backend.md`
packages/api/src/*.ts           helpers (page-slug, terms, ...) with unit tests; rate-limit.ts is the Postgres rate limiter (`buzz_rate_limit`)
packages/api/src/check-in-code.ts  rotating check-in codes: stored key + HMAC of a 30 s window, current and previous accepted, secret derived from AUTH_SECRET (no extra env var); tests pass a code from `tests/helpers/check-in-code.ts`, never the stored key
packages/api/src/waitlist.ts    RSVP capacity (seats = `maxCheckIns`), waitlist promotion; every RSVP/cancel/seat change locks the event row first
packages/api/src/series.ts      recurring events: occurrences are real rows, dates keep the Atlanta wall-clock time
packages/api/src/notify.ts      every email and Discord channel post the chapter sends on its own (committee decisions, event changes, election phases); `mail.ts` is the Gmail transport; call after the transaction commits, never inside it
packages/db/src/schema.ts       Drizzle schema, which the TypeScript code reads and writes through (it no longer makes the tables: goose does); all tables are prefixed buzz_
packages/db/scripts/            seeds
packages/auth/src/              NextAuth config and auth()
packages/mcp/src/               the TypeScript MCP server, kept for rollback (`.mcp.json` runs `sites/backend/cmd/buzz-mcp`)
packages/contract/              the Connect contract: `proto/buzz/v1/*.proto`, `src/gen` (generated TypeScript, committed), `src/client.ts`; the generated Go is `sites/backend/internal/gen`; regenerate with `bun run --cwd packages/contract generate`
sites/backend/                  Go service (stdlib net/http), its own Go module: `cmd/server`, `cmd/buzzctl` (`migrate up|adopt buzz|bot`; `discord register`, which sends the commands the Go router has, checked against `cmd/buzzctl/testdata/commands.golden.json`, the TypeScript bot's), `cmd/buzz-mcp` (the MCP server `.mcp.json` runs, the Go port of `packages/mcp`: see `docs/go-backend.md`), `internal/rpc` (Connect mux, access interceptor, `access.golden`, `SplitShadow`: a call with `x-buzz-shadow` is served by a second stack on a read-only pool; one subpackage per ported router, `notification`, `resume`, `committee`, `page`, `announcement`, `headshot`, `mentorship`, `election`, `member`, `event` (the reads, the officer's writes, and the member's check-in, RSVP and cancel), `audit` and `chapter` so far, and `rpctest` for their tests), `internal/auth` (internal secret, session lookup, `AuthService`), `internal/{mail,notify}` (Gmail and the Discord channel post, same env names as `packages/api`), `internal/{db,testdb,ratelimit,terms,series,aggregates,audit,jstext,jstime,checkincode}`, `internal/cron` (`CRON_SECRET` check and the cron route handler; `cmd/server/cron.go` serves `/api/cron/elections`, which a rewrite in `vercel.toml` sends here, and `cmd/server/drain.go` serves `POST /internal/election/announcements/drain`, which the facade calls in `after()` with `x-buzz-internal`; it must never be routed publicly), `internal/election` (the phase flow of elections: `Advance`, `RunScheduledFlips`, `TallyRows`; the announcement outbox `buzz_election_announcement`, written by a flip and sent by `Drain`: nothing in TypeScript reads or writes it), `internal/bot` (the Discord bot: `lib`, `discord`, `discord/safetext`, `discord/client` are libraries; `events` (an event's name, date, checklist and overview text: pure), `handlers` (the router, `/ping`, `/setup`, `/config`, `/mytasks`, `/task`, `/event`) and `endpoint` (`/internal/discord/{interactions,deferred}`, behind the internal secret, which the TypeScript endpoint reaches only for what `sites/discord-bot/src/http/go-routes.ts` lists: empty so far); `reminders` is the daily job, served by `cmd/server/botcron.go` at `/api/cron/discord-reminders` on the live mux, behind `CRON_SECRET`), `version.go` (the root package, which embeds `package.json` so the service reports the repo version), `db/migrations/{buzz,bot}` (the goose migrations, the one source of the schema: sqlc and the test databases read them; an applied file never changes), `internal/migrate` (`Up` and `Adopt`), `tools/go.mod` pins golangci-lint, govulncheck and sqlc; a Vercel service beside the web app (`vercel.toml`), public only at `/api/backend/*` and `/api/cron/elections`, see `docs/go-backend.md`
sites/discord-bot/              the events Discord bot: src/ (its endpoints are `src/http/`, served by the web routes `api/discord/interactions` and `api/cron/discord-reminders`; `GO_ROUTES` in `src/http/go-routes.ts` lists the commands and custom_id prefixes forwarded to the Go service, empty so far), its schema is goose's (`sites/backend/db/migrations/bot`); `src/db/schema.ts` maps it for Drizzle and writes are TypeScript in `src/db`, its own README and docs/
sites/web/src/app/(marketing)/  public pages, prerendered; [slug] serves CMS pages
sites/web/src/app/portal/(member)/        member portal pages (needs a session)
sites/web/src/app/portal/(member)/admin/  officer pages; adminNav lives in sites/web/src/data/portal.ts
sites/web/src/app/api/          route handlers (trpc, rpc: the browser's proxy to Go, auth, health, resume; the scheduled election flips are the Go backend's `/api/cron/elections` (`Authorization: Bearer $CRON_SECRET`, schedule and rewrite in vercel.toml); discord/interactions and cron/discord-reminders: the Discord bot's endpoints, thin re-exports of `@buzz/discord-bot`, which reads its own `DISCORD_*` variables and `CRON_SECRET` per request, never through `src/env.ts`)
sites/web/src/components/ui/    vendored Watermelon UI (do not hand-fix; `bun run ui:add`)
sites/web/src/components/site/  editorial components built on ui
sites/web/src/data/             content constants and cached loaders (chapter-events.ts, pages.ts)
sites/web/src/trpc/             tRPC client/server glue for the app
sites/web/src/rpc/              the Connect client that replaces it (P20 to P23, nothing uses it yet): `server.ts` (`prefetch`, `load` over the private binding), `client.tsx`, `hydrate.tsx`, and the browser proxy `proxy.ts` behind `app/api/rpc/[...path]` (forwards a method only when its service is in `LIVE`, empty until a page moves onto Connect, and its tRPC path is in `GO`, never the upload routes' `ROUTE_ONLY` calls; allow-list in `services.ts`, see `docs/go-backend.md`)
tests/                          all root tests (bun test), by area: api/ (routers, api helpers, auth), integration/ (needs Postgres: *.integration.test.ts, the load test), db/ (migration SQL, connection URLs), web/ (site code and every .tsx suite), mcp/, parity/ (the Go parity harness, `bun run parity`), repo/ (repo-wide rules); shared setup/, helpers/, mocks/
scripts/                        vercel-build.mjs, bundle-budget.mjs (per-route gzip budget, raise a line on purpose), axe-marketing.mjs (axe on built marketing routes), smoke.mjs, uptime.mjs, site-url.mjs, install-gitleaks.sh, start-database.sh (local Postgres in Docker), bench-procedures.ts, fonts/
vercel.toml                     the one Vercel config: services (`frontend` = sites/web, `backend` = sites/backend), crons, rewrites; `tests/repo/deploy.test.ts` pins it, and no rewrite may send `/rpc` or `/internal` to the backend; Root Directory is the repo root, see `docs/go-backend.md#p2-cutover`
config/gitleaks/                gitleaks.toml (secret-scan rules) and version (the pinned gitleaks release)
.github/                        CI workflows, Dependabot, CODEOWNERS, SECURITY.md (reporting policy)
```

## Commands (run from repo root; Bun for JS, Go only via the toolchain line)

Use `bun`, `bun run`, `bun x`. Never npm, pnpm, npx, bunx. Go comes only from the `toolchain` line in `sites/backend/go.mod`. Spell out `bun run test`: bare `bun test` skips the DOM setup.

- `bun run dev`, `bun run build`, `bun run vercel-build` (builds the web app; migrating is the backend service's production build, `vercel.toml`)
- `bun run check` = turbo `//#lint lint typecheck //#typecheck:self //#format:check //#test test test:db` (the last two are the Discord bot's unit and PGlite tests; `lint`, `typecheck`, `test` and `test:db` also run `golangci-lint`, `go vet` plus `go build`, and `go test` in `sites/backend`, whose database tests run when `TEST_DATABASE_URL` is set)
- `bun run test` = `test:node` (`--isolate`, ignores `*.tsx`) then `test:dom` (`.test.tsx`, happy-dom preload in `tests/setup/dom.ts`)
- `bun run typecheck` (tsrs, fast) and `bun run typecheck:tsc` (tsc, the deciding check)
- `bun run format:write`, `bun run lint:fix`
- `bun run db:migrate` (`buzzctl migrate up buzz` on `DATABASE_URL_UNPOOLED` or `DATABASE_URL`, a disposable DB only; a Neon pooled host is mapped to its direct one; needs the Go toolchain) and `db:seed | db:seed:calendar`. The bot's schema: `go run ./cmd/buzzctl migrate up bot` from `sites/backend`, as the owner, with the `discord_bot` schema made first
- `bun run smoke` = `bun scripts/smoke.mjs` against the live site
- Discord bot (`sites/discord-bot`, `bun run --cwd sites/discord-bot <script>`): `test`, `test:db`, `test:db:concurrency` (needs `CONCURRENCY_DATABASE_URL` and `BOT_APP_PASSWORD`, see its README), `commands:register <guild-id>...` (replaces those servers' slash commands; needs the Discord env vars, never run it in a test)
- `bun run parity`: the TypeScript-against-Go parity harness (`tests/parity`; needs the Go toolchain and `TEST_DATABASE_URL`, CI job `parity`)
- `bun run hooks:install` and `bun run gitleaks:install`: pre-push secret scan, rules in `config/gitleaks/gitleaks.toml`

## Tests

- The bot's tests are excluded from root `test:node` because they need their own preload (`sites/discord-bot/test/support/setup.ts`); they run as the turbo tasks `test` and `test:db` from that folder.
- bun test. Mock modules with `mock.module(...)` (see `tests/api/page-router.test.ts`: mock `packages/auth`, then `await import` the router).
- Rate limits live in Postgres and take the caller's `ctx.db`, so a router test's fake `db` is wrapped in `withMemoryLimiter(db)` (`tests/helpers/rate-limit.ts`) and clears counts with its `resetRateLimits()`. The real SQL is `tests/integration/rate-limit.integration.test.ts`.
- Router tests use a fake `db`; `*.integration.test.ts` use a real Postgres through `TEST_DATABASE_URL` only and wrap the suite in `describe.skipIf(!process.env.DATABASE_URL)`.
- `tests/setup/env.ts` (bunfig preload) copies `TEST_DATABASE_URL` into `DATABASE_URL` and deletes it when unset, so unset means DB suites skip. It never loads the repo-root `.env`: export `TEST_DATABASE_URL` in the shell, and no deployment secret reaches a test. It also runs `guardTestDatabase` (`packages/mcp/src/checks.ts`) on a set URL and throws before any test starts unless the URL is a lower-case `postgres(ql)://` one on a non-empty localhost, 127.0.0.1 or ::1 host, with no whitespace, neon.tech, `#`, `@` in the query, unreadable query, or `host`/`hostaddr`/`dbname`/`database`/`service` key (the rules of the Go guards).
- `.tsx` tests need the happy-dom preload; they only run in `test:dom`.
- The bot's database tests start from one migrated PGlite data directory. `migratedDump()` in `test/db/harness.ts` builds it once (about 10 s on a busy machine) and keeps it in `sites/discord-bot/node_modules/.cache/pglite-migrated`, named by a hash of the harness, the migrations and the PGlite version; every other test file loads it. `createMigratedDb()` restores it unless a `beforeMigrations` step needs a database built from nothing. Call it from a `beforeAll` with `HOOK_TIMEOUT_MS`, as `handler-db.ts` does: built inside a test, the boot counted against that test's timeout and failed the first test of the file under load. `test:db` runs with bun's default 5 s test timeout.
- `tests/integration/check-in.load.test.ts` writes its throughput JSON only when `BENCH_JSON` names a file; `scripts/bench-procedures.ts` takes the same variable.

## Turbo

`check`, `typecheck`, `typecheck:tsc` are cached by input. Turbo has no named input sets (that is Nx), so the globs the root tasks share live once in the script-less tasks `//#sources` and `//#bot-sources` in `turbo.json`; each root task depends on them and so folds their hash into its own. The bot's `test` and `test:db` do not wait for the root `//#test`; CI runs them in their own `bot-test` job. The cache is shared across git worktrees, so a second worktree can replay green logs without running anything: add `--force` for independent verification. In Git Bash prefix with `MSYS_NO_PATHCONV=1` or `//#lint` is rewritten into a path. `SKIP_ENV_VALIDATION=1` skips portal env validation.

Remote cache (Vercel, team `sasegt`) is optional and off by default. Locally: `bun x turbo login`, then `bun x turbo link` and pick `sasegt`. CI reads repo secret `TURBO_TOKEN` (Vercel access token scoped to `sasegt`) and repo variable `TURBO_TEAM` (team slug); when either is empty, e.g. fork PRs, turbo uses the local cache that `actions/cache` restores. The build job also restores `sites/web/.next/cache`, which turbo leaves out of its outputs. `remoteCache.signature` stays off: with it on and no `TURBO_REMOTE_CACHE_SIGNATURE_KEY`, uploads fail with "artifact signature error". `bun run vercel-build` runs `next build` directly, not turbo, so Vercel builds do not use the remote cache.

## Dependencies

- `bunfig.toml` uses the isolated linker, so a package imported by a root file (tests, `eslint.config.ts`, `prettier.config.ts`) must be declared in the root `package.json`, and one only a workspace imports must not be. `bun why <pkg>` lists who needs it. Root keeps `drizzle-orm`, `react`, `react-dom`, `@modelcontextprotocol/sdk`, `@bufbuild/protobuf`, `@connectrpc/connect`, `@connectrpc/connect-query`, `@tanstack/react-query`, `@trpc/server` and `zod` because tests import them (`tests/web/rsvp.test.tsx` renders on the server with `react-dom/server`); `nodemailer` and `@types/react*` reach root code through the workspaces and are not repeated there; `typescript-7` is declared at the root because `typecheck:tsc:self` runs its bin.
- Every workspace and the root type-check with TypeScript 7 (`target`/`lib` ES2025 in `tsconfig.base.json` and the bot's tsconfig). TypeScript 6.0.x is installed only as a library: typescript-eslint reads the compiler API and its peer range stops below 6.1.0, and the MCP server imports `typescript` at runtime to parse routers (`packages/mcp/src/procedures.ts`); TypeScript 7 exposes no stable JS API. Where both are installed (root, `packages/mcp`) the `tsc` bin is 6.x, so their `typecheck:tsc` scripts run `bun node_modules/typescript-7/bin/tsc`; elsewhere `tsc` comes from the `typescript-7` alias, and `sites/web` declares `typescript` `^7` itself because Next looks it up by that name. `tsrs` is the Rust port of TypeScript 7.1 beta: kept as the fast local check (`bun run typecheck`, about 3.5 s for the root program against 41 s for tsc) and run in CI with `continue-on-error`, so only `typecheck:tsc` gates a merge. Dependabot ignores `typescript`, `typescript-7` and `tsrs`; move them by hand, together.
- `next-auth` stays on `5.0.0-beta.32`, pinned exactly in every workspace and ignored by Dependabot: there is no stable v5 (npm `latest` is still 4.24.x, `beta` is 5.0.0-beta.32), so a range would drift between betas and `latest` would be a downgrade to v4.
- `nodemailer` 10 ships its own types, so there is no `@types/nodemailer`. Only `packages/api` declares it; `tests/integration/rsvp.integration.test.ts` mocks it by name without a root entry.
- `postgres` (postgres.js) is a devDependency of `@buzz/db` for the two seed scripts only. The app and the migrations use `pg`.

## Safety

- The repo-root `.env` is the PRODUCTION database. Never run tests, migrations or scripts against it. `bunfig.toml` sets `env = false` so Bun does not auto-load it.
- Test against a disposable Postgres and export both `DATABASE_URL` and `TEST_DATABASE_URL` to it before `db:migrate` and `check`.
- Never probe `/api/health` or any DB-backed route for uptime or liveness; it wakes and loads the production database. Check the footer version on `/` instead (`buzz_status`).
- Do not paste secrets into commits, PRs or logs.

## Workflow

1. Branch from `origin/main` (`feat/...`, `fix/...`); use a git worktree for parallel work.
2. Commit, push, open a PR to `main`. Commits and PRs carry no AI co-author or attribution lines.
3. Run CI locally on a disposable Postgres in a clean tree: `bun run check` (use `--force`).
4. Merge with `gh pr merge N --merge`. CI runs on pull requests and on pushes to `main` only, so a branch pushed without a PR runs nothing.
5. Check the Vercel commit status on the merge commit (`buzz_status`), then `bun scripts/smoke.mjs`, then GitHub CI on `main` (`gh run list --workflow CI --branch main --limit 1`). GitHub CI checks out a shallow clone, so tests that read git history can pass locally and fail there.

## Content Security Policy

`sites/web/csp.ts` builds the policy, `next.config.ts` serves it, `tests/web/csp.test.ts` pins it. One policy covers every route, because a browser fixes it when the document loads and App Router links keep that document: a per-route exception only works for the first page a visitor opens (we tried it; clicking from `/about` to `/status` blocked the uptime fetch). Requests may go to this origin and `raw.githubusercontent.com` (the `/status` uptime JSON) only; Vercel Analytics and Speed Insights use `/_vercel/*`. Images keep `https:` because officers embed images by URL in CMS Markdown (`markdown.tsx`), published and in the editor preview; narrow it to this origin once page-builder uploads land. A new third-party host is a deliberate edit to `csp.ts`. Scripts keep `'unsafe-inline'` on purpose. A nonce exists only on pages rendered per request. Measured on Next 16.4.6 with the documented `proxy.ts` plus `await connection()` in the root layout: with `force-static` dropped from `(marketing)/layout.tsx`, every marketing page, `/status` and `/portal/signin` became dynamic and lost the CDN-cached prerender; with it kept they stay static but ship 55 script tags without a nonce, and the browser blocks all of them. SRI does not rescue it, because `/` carries 39 inline scripts whose text differs per page. Do not retry without a new idea, for example a nonce on `/portal` only, whose member pages are already dynamic.

Production migrates during the backend service's Vercel production build (`vercel.toml` runs `buzzctl migrate up buzz` before `go build`, `VERCEL_ENV=production` only); previews skip migrations because they share the production DB. The bot's migrations are the owner's, by hand.

## Versioning

One version for the whole repo, shown as `vX.Y.Z` in the footer, the MCP server version and every workspace `package.json`. The site's MAJOR.MINOR is `version` in `sites/web/package.json`; PATCH is first-parent commits since that line last changed and rolls into MINOR at 100. For a feature release worth naming, edit the `version` of every workspace package.json (root, `packages/*`, `sites/*`) to the same new `X.Y.0` (`tests/repo/versions.test.ts` enforces it) and add a row to the README version table. Never change `sites/web/package.json`'s version line otherwise: that resets the footer patch. `buzz_status` flags a workspace that differs from the site.

## How-to

Add a tRPC procedure
1. In `packages/api/src/routers/<name>.ts` add a key to the router: `adminProcedure` for officers, `protectedProcedure` for signed-in members, `superAdminProcedure` for role changes. Validate with `.input(z.object(...))`, then `.query` or `.mutation`.
2. New router file: export it with `createTRPCRouter` and add it to `appRouter` in `packages/api/src/root.ts`.
3. Test it in `tests/api/<name>-router.test.ts` (fake db) and, for SQL behavior, `tests/integration/<name>.integration.test.ts`.

Add a table + migration
1. Write a new goose file in `sites/backend/db/migrations/buzz`: `00002_<name>.sql`, the next number, with `-- +goose Up` and plain SQL (`-- +goose StatementBegin` and `StatementEnd` around a body with a `;` in it). An applied file never changes; add another. Give each new column the SQL default the Go code needs (`gen_random_uuid()::text`, `now()`): Go writes skip Drizzle's `$defaultFn`.
2. Mirror it in `packages/db/src/schema.ts` with `createTable("name", ...)` and index/constraint names through `idx("...")` (prefix `buzz_`), because the TypeScript code reads that file, not the SQL.
3. `bun run db:migrate` on a disposable DB (`DATABASE_URL`), then `cd sites/backend && CGO_ENABLED=0 go tool -modfile=tools/go.mod sqlc generate`; CI fails on a stale `internal/db`. Production applies it in the backend service's build, before `go build`.
4. The bot's database is separate: a file in `sites/backend/db/migrations/bot`, with the `bot_app` REVOKEs and grants repeated for a new object. Production is a manual owner step, migrations before code: `go run ./cmd/buzzctl migrate up bot` from `sites/backend` with the owner's direct URL (`sites/discord-bot/docs/RUNBOOK.md`).
5. A database that Drizzle built is not run with `up`: the owner runs `buzzctl migrate adopt buzz` (and `bot`) once, which checks its schema is the one Drizzle left (`sites/backend/db/migrations/drizzle-dump`) with a read-only `pg_dump` and records the baseline as applied.

Add a portal admin page
1. Create `sites/web/src/app/portal/(member)/admin/<name>/page.tsx`; prefetch with `api.<router>.<proc>.prefetch()` and wrap in `HydrateClient` like `admin/pages/page.tsx`.
2. Add an entry to `adminNav` in `sites/web/src/data/portal.ts`.
3. The real gate is the `adminProcedure` it calls, not the layout redirect.

Add a public CMS page
No code: an officer opens `/portal/admin/pages`, writes Markdown, sets a slug and publishes; it is served at `/{slug}` by `(marketing)/[slug]/page.tsx` (loader `sites/web/src/data/pages.ts`, cached, tag `pages`). Slugs that collide with a static route are rejected: when you add a top-level route folder, add its name to `RESERVED_PAGE_SLUGS` in `packages/api/src/page-slug.ts` (a test enforces this). For a coded page add `(marketing)/<name>/page.tsx`.

How the page builder stores things: `buzz_page` is only what is live (the public site reads nothing else, so it works on a database that has not run migration 0019). Every save goes to `buzz_page_version`: one open draft per page is edited in place, a publish stamps it and copies it onto `buzz_page`, a restore opens a new version from an old one. A slug change at publish leaves a `buzz_page_redirect` row (old slug to the page, not to a slug, so chains are one hop); `[slug]/page.tsx` answers 308 for it only when no live page owns the slug. Publish, unpublish and delete return the addresses to drop (`revalidate`); the editor passes them to the `revalidatePages` server action. Not from the tRPC handler: tRPC streams, so work in the handler runs after the Response is returned and Next drops it. Uploaded images are `buzz_page_image` (WebP, 1600 px wide at most, base64), uploaded at `/api/admin/page-image` and served at `/page-image/{id}`; Markdown references them by that URL.

## ui-sdk

`@ui-sdk/react` and `@ui-sdk/core` (pinned betas) are installed in `sites/web`; `globals.css` declares the `ui-sdk` layer and imports `@ui-sdk/core/web.css` into the lowest `ui-sdk` layer, not `components` as the ui-sdk docs show: web.css styles `[data-slot="button"]`, `input`, `select-*` and bare `a`, the same slots the vendored Watermelon UI uses, so in `components` it restyles the whole site. In `ui-sdk` the site's Preflight and utilities win, so a ui-sdk component needs its own utilities for padding and borders (Preflight resets them). Before using ui-sdk, follow the `ui-sdk` skill if it is installed, and read `sites/web/node_modules/@ui-sdk/react/docs/llms.txt`. To build a new component, also search `sites/web/node_modules/@ui-sdk/react/docs/core.md` by heading (it is large) and read `rendering.md` next to it. The vendored Watermelon UI in `sites/web/src/components/ui/` stays as is.
