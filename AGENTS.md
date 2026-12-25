# AGENTS.md

Rules and reference for coding agents working on buzz, the GT SASE chapter site and member portal. It is a Bun monorepo: a Next.js web app, a Go backend it calls over Connect, and Postgres.

Other docs: `docs/developer-guide.md` (setup and releases, for people), `README.md` (how each feature behaves), `docs/site-structure.md` (diagrams), `docs/go-backend.md` (backend reference), `docs/discord-bot/` (the bot).

## Safety

- Treat the repo-root `.env` as the PRODUCTION database. Never run tests, migrations or scripts against it. `bunfig.toml` sets `env = false` so Bun does not load it.
- Test only against a disposable Postgres server. Export both `DATABASE_URL` and `TEST_DATABASE_URL` to it before `db:migrate` and `check`.
- The server must be disposable, not only the database. The Go suite creates the roles `migration_owner`, `other_role` and `bot_app` and sets a password on `bot_app`, and roles belong to the whole server. Use `pgx create <name>` or `scripts/start-database.sh`.
- Never probe `/api/health` or any route that reads the database to see if the site is up. It wakes the production database. Read the footer version on `/`, or use `buzz_status`.
- Do not paste secrets into commits, PRs or logs. The repo is public, and CI scans every commit. An example Postgres URL must use `<password>`.
- Never edit a migration that has been applied. Add a new one.
- Production runs Postgres 17, but CI and `start-database.sh` run 18. Write no SQL that only 18 has (`uuidv7()`, virtual generated columns, `RETURNING OLD/NEW`): tests would pass and production would fail.

## Workflow

1. Branch from `origin/dev` (`feat/...`, `fix/...`). Use a git worktree for parallel work.
2. Commit, push and open a PR into `dev`. Commits and PRs carry no AI co-author or attribution lines.
3. Merge with `gh pr merge N --merge` once `ci-ok` passes and the review comments are handled.
4. A release is one PR from `dev` to `main`, merged with a merge commit. Only `main` deploys. Vercel builds no previews.
5. After a release, check CI on `main` (`buzz_status`, or `gh run list --workflow CI --branch main --limit 1`).

CI runs on pull requests and on pushes to `main`, so a branch without a PR runs nothing. CI checks out a shallow clone, so a test that reads git history can pass locally and fail there.

## MCP server

`.mcp.json` registers `sites/backend/cmd/buzz-mcp`. It reads the source each time it is called, so trust it over any list in prose, this file included. The first start compiles it, which takes about a minute. If your client gives up sooner, run `go build -C sites/backend ./cmd/buzz-mcp` once.

| Tool | What it does |
| --- | --- |
| `buzz_find [q] [in=rpc\|table\|route\|cmd\|migration] [page]` | Finds names that contain `q`. An exact name or a single hit returns the detail. With no arguments it returns counts. For tables it reads the baseline migrations and tables created or dropped later, but not columns changed later |
| `buzz_check tasks=[lint\|typecheck\|format\|test\|typecheck:tsc] [force]` | Runs the checks and prints `PASS` or the failing lines. `test` is refused unless `TEST_DATABASE_URL` points at a local scratch database |
| `buzz_status` | Site version, Vercel and CI status of `main`, and the live footer version |

`cmd/buzz-mcp/budget.txt` caps the size of each response, and `TestBudget` fails over a cap.

## Layout

| Path | What is there |
| --- | --- |
| `sites/web/src/app/(marketing)/` | Public pages, prerendered. `[slug]` serves the pages officers write |
| `sites/web/src/app/portal/(member)/` | Member pages, which need a session |
| `sites/web/src/app/portal/(member)/admin/` | Officer pages. The menu is `adminNav` in `src/data/portal.ts` |
| `sites/web/src/app/api/` | `rpc` (the browser's proxy to Go), `auth`, `health`, `discord/interactions` |
| `sites/web/src/components/ui/` | Vendored Watermelon UI. Do not hand-edit; use `bun run ui:add` |
| `sites/web/src/components/site/` | Our own components |
| `sites/web/src/data/` | Site text, and the cached loaders public pages read the database with |
| `sites/web/src/lib/` | Shared helpers: `terms` (semesters), `page-slug`, `committee-cycle`, `upload-limit` |
| `sites/web/src/rpc/` | How portal pages call Go. See below |
| `sites/web/src/server/` | The Discord relay and `auth-env.ts` |
| `sites/web/public-config.ts` | The public origin (`SITE_URL`) and the uptime address. No other source file may name the origin |
| `packages/auth/` | NextAuth config, `roles.ts`, `db.ts` (the web app's one database pool), `tables.ts` (the four Auth.js tables), `proxy-guard.ts` (which origins may receive a Google code) |
| `packages/contract/` | The `.proto` files and the generated TypeScript. The generated Go is `sites/backend/internal/gen` |
| `sites/backend/cmd/` | `server`, `buzzctl` (migrations, Discord command registration), `buzz-mcp` |
| `sites/backend/internal/rpc/` | One package per Connect service, the access interceptor and `access.golden` |
| `sites/backend/internal/bot/` | The Discord bot |
| `sites/backend/db/migrations/{buzz,bot}` | The migrations, the only source of the schema |
| `sites/backend/tests/` | Go tests that use only a package's exported API |
| `tests/` | Bun tests: `contract/`, `db/`, `web/`, `repo/`, with `setup/`, `helpers/` and `mocks/` |
| `scripts/` | Build, bundle budget, axe, smoke, deploy check, uptime, local database |
| `vercel.toml` | The one Vercel config: both services, crons and rewrites. `tests/repo/deploy.test.ts` pins it |
| `config/gitleaks/` | Secret-scan rules and the pinned gitleaks version |

### Who reads and writes the database

- Go writes everything except the four Auth.js tables, which the web app writes.
- Portal pages read through Go. Public pages read Go's tables with plain SQL, in the loaders in `sites/web/src/data`.
- Those loaders must not catch a database error (`tests/web/public-loader-errors.test.ts`). When a render throws, Next keeps the last good page. An empty answer would be cached over it as a 404 or an empty calendar.
- `next build` fails for the same reason when `DATABASE_URL` is unreachable, and Vercel keeps the old deployment. With no `DATABASE_URL` the loaders return early, which the CI `build` job relies on.
- `PublicService` (`/api/public`) is the only Connect service that answers without a session. The web app does not call it yet.

### Calling Go from the web app (`sites/web/src/rpc`)

- `server.ts`: `prefetch` starts a query for a client `useQuery` to find; `load` awaits one that a server component needs itself.
- `hydrate.tsx`: `HydrateClient` wraps the client components. `invalidate.ts`: `useInvalidate()` marks data stale after a write. `errors.ts`: turns an error into text.
- One converter file per area turns a message into the plain shape a component reads.
- `proxy.ts` forwards a browser call only for methods in `ALLOWED` that are not in `ROUTE_ONLY` (both in `services.ts`). Go decides who may call a method.

### Paths that go straight to Go

`vercel.toml` sends these to the backend, so no Next route may take them: `/api/backend/*`, `/api/public/*`, `/api/cron/elections`, `/api/cron/discord-reminders`, `/api/portal/resume`, `/api/portal/admin/members/*/resume`, `/api/portal/headshot`, `/api/admin/page-image`, `/board/photo/*`, `/page-image/*`, `/events.ics` and `/events/*/calendar.ics`.

No rewrite may ever send `/rpc` or `/internal` to the backend. They are private, and `tests/repo/deploy.test.ts` checks it.

## Commands

Run them from the repo root. Use `bun`, `bun run` and `bun x`, never npm, pnpm, npx or bunx. Always spell out `bun run`, because Bun has its own `test`, `build`, `fmt` and others. Go comes from the `toolchain` line in `sites/backend/go.mod`.

| Command | What it does |
| --- | --- |
| `bun run dev`, `bun run build` | The web app |
| `bun run check` | Lint, types, format and all tests, Go's included |
| `bun run test` | `test:node` (`*.test.ts`), then `test:dom` (`*.test.tsx`) |
| `bun run typecheck` | tsrs, fast. `bun run typecheck:tsc` is the one that decides |
| `bun run lint`, `bun run lint:fix` | `next typegen`, then `bun lint --no-script`. Rules are under `[lint]` in `bunfig.toml`; there is no eslint |
| `bun run format:write` | Prettier |
| `bun run db:migrate` | Applies buzz's migrations to `DATABASE_URL_UNPOOLED` or `DATABASE_URL`. Disposable databases only |
| `bun run --cwd packages/contract generate` | Regenerates the contract's Go and TypeScript |
| `bun run smoke` | Loads the live site's main pages |
| `bun run gitleaks:install`, `bun run hooks:install` | The secret scan before each push |

From `sites/backend`:

- `go run ./cmd/buzzctl migrate up bot` applies the bot's migrations, as the owner, once the `discord_bot` schema exists.
- `go run ./cmd/buzzctl discord register <guild-id>...` replaces those servers' slash commands. `--print` sends nothing. Never run it in a test.

Notes:

- Every tool runs on Bun through `[run] bun = true` in a `bunfig.toml`. Bun reads only the one in the current directory, so each JavaScript workspace needs its own (`tests/repo/bun-runtime.test.ts`).
- `bun lint` prints `<error ...>` blocks when an agent runs it. `-f stylish` gives the usual lines.
- In Git Bash, prefix turbo commands with `MSYS_NO_PATHCONV=1`, or `//#lint` is rewritten into a path.
- `SKIP_ENV_VALIDATION=1` skips the check of the portal's environment variables.

## Tests

- Mock modules with `mock.module(...)`, then `await import` the code under test. See `tests/web/revalidate-board.test.ts`.
- Test a component that calls Go with `renderWithRpc` (`tests/helpers/rpc.tsx`).
- `.tsx` tests need the simulated browser, so they run only in `test:dom`.
- Tests that need a database read `TEST_DATABASE_URL`, migrated first, and skip when it is unset. `tests/setup/guard.ts` refuses any URL that is not a local Postgres.
- A Go test that uses only a package's exported API lives in `sites/backend/tests/<area>` as `package <area>_test`. One that needs unexported names stays beside its code.
- `go test` prints `(cached)` when inputs did not change. Add `-count=1` to force a run.

## CI

One workflow, `.github/workflows/ci.yml`:

1. **Check:** lint, format and types; the contract; the secret scan of every commit.
2. **Test and build**, in parallel: web tests, Go tests in two shards, Go linters, the bot's database, the build, axe with data, the reproducible Go build.
3. **`ci-ok`:** passes only if everything before it did.
4. **`deploy`**, on `main` only: waits for Vercel's status on the commit, then loads the live pages. Vercel does the deploying, whether or not the gate passed.

- The GitHub ruleset "PR with ci-ok" allows a change into `main` or `dev` only by a PR that passed `ci-ok`. No approval is needed and nobody is exempt. It is under Settings, Rules, not in a file here.
- A new job must be added to the `needs` of `ci-ok` (`tests/repo/ci.test.ts`).
- A redeploy or rollback on vercel.com runs no check. After a redeploy, re-run the `deploy` job. After a rollback, use `bun run smoke`.
- The `build` job has no database, so it sees only empty pages. The `axe-data` job seeds a database and builds without any cache, because a cached build would replay the empty pages.
- Only pushes to `main` save the large caches. A cache saved on a PR is visible to that PR alone and fills the repo's 10 GB limit.
- `scripts/bundle-budget.mjs` caps the JavaScript each page loads. A new portal page needs a line there.
- `uptime.yml` is separate.

### Turbo

- Turbo caches checks by their inputs, and worktrees share the cache. Add `--force` to really run a check again.
- Globs that the root tasks share are in the task `//#sources` in `turbo.json`.
- The remote cache (Vercel team `sasegt`) is optional: `bun x turbo login`, then `bun x turbo link`. CI uses the secret `TURBO_TOKEN` and the variable `TURBO_TEAM`.
- **A production build must never read the remote cache.** Entries are not signed, so anything holding `TURBO_TOKEN` could plant one. `scripts/vercel-build.mjs` keeps production on the local cache, and `tests/repo/deploy.test.ts` checks it.

## Dependencies

- Bun links packages in isolation. A package that a root file imports (tests, `prettier.config.ts`) must be in the root `package.json`; one that only a workspace imports must not be. `bun why <pkg>` shows who needs it.
- Dependabot writes `bun.lock` with an older Bun, which drops the `"trustedDependencies": []` line and the `libc` field of the Linux packages, and CI does not notice. Before merging one of its PRs, read the lock's diff, put those back from `main`, and check that `bun install --lockfile-only` with Bun 1.5.0 reports no changes.
- `typescript` (7.1) and `tsrs` (pinned exactly) move together, by hand. Dependabot ignores them. Do not add `typescript-eslint` or `eslint-config-next`: they need TypeScript 6.
- `next-auth` stays pinned at `5.0.0-beta.32`. There is no stable v5, and npm's `latest` is v4, which would be a downgrade.
- Keep `"trustedDependencies": []` in the root `package.json`. Vercel first runs an older Bun that cannot read the lockfile, and the empty list stops it running any package's install script. If a package ever needs its script, add that one name.
- Do not set `minimumReleaseAge`. That older Bun would fail the install when a needed version is too new.

## Deploying and migrations

- The backend's production build on Vercel runs `buzzctl migrate up buzz`, then builds the server. A failed migration fails the build, and the old version stays live.
- The bot's migrations are run by hand, by the owner, before the code that needs them (`docs/discord-bot/RUNBOOK.md`).
- The Go build is reproducible: CI builds it twice and compares. A Go upgrade edits `sites/backend/go.mod`, `sites/backend/tools/go.mod` and `vercel.toml` together, and a test keeps them equal.
- `docs/go-backend.md#deploying` has the project settings, and `docs/go-backend.md#rolling-back` the rollback.

## Versioning

- One version for the whole repo, shown as `vX.Y.Z` in the footer.
- `X.Y` is `version` in `sites/web/package.json`. `Z` counts the merges into `main` since that line changed, and rolls into `Y` at 10 (4.1.9, then 4.2.0).
- For a release worth naming, set the same new `X.Y.0` in every workspace `package.json` (`tests/repo/versions.test.ts`) and add a row to the table in `README.md`. Do not touch that line otherwise, because it resets `Z`.

## How to

### Add a Connect method

1. Add the rpc to `packages/contract/proto/buzz/v1/<service>.proto` with its `access` option (member, officer or super admin) and its validation rules. Regenerate the contract.
2. Write the handler in `sites/backend/internal/rpc/<service>`, with tests (`rpctest`), and update `access.golden`.
3. For a new service, add it to `ALLOWED` in `sites/web/src/rpc/services.ts`.
4. In the web app, read it with `useQuery(Service.method.x, input, { select })` and write it with `useMutation`, then `useInvalidate()`. Put the plain shape in that area's converter file.

### Add a table

1. Add the next numbered file in `sites/backend/db/migrations/buzz`, with `-- +goose Up` and plain SQL. Wrap a body that contains `;` in `-- +goose StatementBegin` and `StatementEnd`.
2. Prefix the table with `buzz_`. Give new columns the SQL defaults the Go code needs (`gen_random_uuid()::text`, `now()`).
3. Run `bun run db:migrate` on a disposable database, then `CGO_ENABLED=0 go tool -modfile=tools/go.mod sqlc generate` in `sites/backend`. CI fails if `internal/db` is out of date.
4. TypeScript mirrors only the four Auth.js tables. If you change one of those, update `packages/auth/src/tables.ts`.
5. If a public page reads the table, name the columns in the query and cover it in `tests/web/public-loaders.integration.test.ts`.

For the bot's tables, use `db/migrations/bot` and repeat the `bot_app` REVOKEs and grants for each new object.

### Add an officer page

1. Create `sites/web/src/app/portal/(member)/admin/<name>/page.tsx`. Start its queries with `prefetch` and wrap the client components in `HydrateClient`, as `admin/pages/page.tsx` does.
2. Add it to `adminNav` in `sites/web/src/data/portal.ts`, and add a line to `scripts/bundle-budget.mjs`.
3. The real gate is the method's `access` option, which Go checks. The layout's redirect is only a courtesy.

### Change public content

- FAQ, sponsors, social links, program text and trip photos need no code: `/portal/admin/site-content`. The text in `sites/web/src/data` shows only until the first save.
- A simple page needs no code: `/portal/admin/pages`.
- For a coded page, add `(marketing)/<name>/page.tsx` and add its name to `RESERVED_PAGE_SLUGS` in `sites/web/src/lib/page-slug.ts`. The first segment of any path that `vercel.toml` sends to Go must be there too. Tests hold Go's copy of the list to it.

### How the page builder stores pages

- `buzz_page` holds only what is live. `buzz_page_version` holds every save: one open draft per page, edited in place.
- Publishing stamps the draft and copies it to `buzz_page`. Restoring makes a new version from an old one.
- Changing a slug leaves a `buzz_page_redirect` row that points to the page, not to the new slug, so there is never a chain of redirects.
- Publish, unpublish and delete return the addresses to refresh, and the editor passes them to the `revalidatePages` server action. The `/api/rpc` proxy cannot do it, because Next drops work done after a response is returned.
- Uploaded images are rows in `buzz_page_image`, served at `/page-image/{id}`.

## Content Security Policy

`sites/web/csp.ts` builds one policy for every route, and `tests/web/csp.test.ts` pins it.

- **One policy, no exceptions per route.** The browser fixes the policy when the first page loads, and links keep that document. An exception works only for people who land on that page.
- Requests may go only to this origin and the host of the uptime file. A new third-party host is an edit to `csp.ts`.
- Images allow any `https:` address, because officers embed images by URL.
- Scripts keep `'unsafe-inline'`. A nonce exists only on pages rendered per request. We measured it: a nonce makes every public page dynamic, or blocks their scripts. Hashes do not help either, because the inline scripts differ per page. Do not retry without a new idea, such as a nonce on `/portal` only.

## ui-sdk

`@ui-sdk/react` and `@ui-sdk/core` are pinned betas. Use them only under `portal/(member)`.

- Their stylesheet is large and blocks rendering, so only `portal/(member)/layout.tsx` loads it, through `src/styles/ui-sdk.css`. `tests/web/public-bundle.test.ts` keeps it out of public pages.
- It goes in the CSS layer `ui-sdk`, not `components` as the ui-sdk docs say. It styles bare `a`, `input` and the slots Watermelon UI uses, so in `components` it would restyle the whole site.
- The site's own styles win over that layer, so a ui-sdk component needs its own utilities for padding and borders.
- A few of its rules that public pages rely on are copied into `globals.css` under `@layer ui-sdk`.
- Before using it, read `sites/web/node_modules/@ui-sdk/react/docs/llms.txt`. For a new component, also search `docs/core.md` there and read `rendering.md`.
