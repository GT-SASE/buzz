# Go backend

`sites/backend` is a Go service that will replace the TypeScript backend (`packages/api`, `packages/mcp`, the bot) one router at a time. Today it has three routes, the RPC mount, which answers only the Next app and only a signed-in member (one method, `Whoami`), and the database layer. Vercel does not run it. The deployed project still builds `sites/web` alone.

## What exists

The module is `github.com/GT-SASE/buzz/sites/backend`. Its dependencies are connect-go, protobuf-go and `connectrpc.com/validate` (which pulls in protovalidate), all for the RPC layer, and pgx for the database.

| Route | Answer |
| --- | --- |
| `GET /api/backend/version` | JSON `{"version", "commit"}` |
| `GET /healthz` | `200 ok` |
| `POST /rpc/<package>.<Service>/<Method>` | a Connect call, see below |
| `GET /healthz/db` | `SELECT 1` on the pool, 2 s at most, and the answer is reused for 15 s whatever the callers do, so a flood cannot keep Neon awake or use up the pool. `200 ok`, or `503 unavailable` with the cause only in the log. `503` as well when `DATABASE_URL` is unset |

The server listens on `$PORT` and defaults to 3001. On SIGTERM or Ctrl-C it stops accepting connections and gives in-flight requests 10 seconds to finish.

`version` is `dev` unless the build sets it with `-ldflags "-X main.version=<MAJOR.MINOR.PATCH>"`. `commit` is the first 7 characters of `VERCEL_GIT_COMMIT_SHA`, as in `sites/web/build-version.ts`. Nothing sets `version` yet, because nothing deploys the service.

Go comes only from the `toolchain` line in `sites/backend/go.mod`. With `GOTOOLCHAIN=auto` (the default), any Go 1.21 or later downloads the pinned release. `sites/backend/package.json` holds the repo version and no dependencies, so Bun links the workspace and creates no `node_modules` there.

`sites/backend/tools/go.mod` pins golangci-lint, govulncheck and sqlc with `tool` directives. It is a separate module so the service has no tool dependencies. sqlc needs `CGO_ENABLED=0` where there is no 64-bit C compiler (it then parses SQL as WebAssembly). Run a tool from `sites/backend` with `go tool -modfile=tools/go.mod <name>`. The first build of golangci-lint takes a few minutes.

## The contract and the RPC layer

`packages/contract` holds the API contract: `proto/buzz/v1/*.proto`, `buf.yaml` and `buf.gen.yaml`. `bun run --cwd packages/contract generate` writes Go to `sites/backend/internal/gen` and TypeScript to `packages/contract/src/gen`. Both are committed and CI regenerates them to check. `buf` and `protoc-gen-es` are pinned by `bun.lock`. `protoc-gen-go` and `protoc-gen-connect-go` are `tool` directives in `sites/backend/go.mod`, so they match the runtime the service links.

Every method sets `option (buzz.v1.access) = ACCESS_MEMBER | ACCESS_OFFICER | ACCESS_SUPER_ADMIN` (`options.proto`). It replaces `protectedProcedure`, `adminProcedure` and `superAdminProcedure`.

`internal/rpc` is the only way to serve a service. `Mux.Register` takes a closure that calls the generated `NewXServiceHandler` with the options it is given, and returns an error when a method has no access option or is streaming. `cmd/server` exits on that error. A closure that drops the options would mount an unguarded service, which `Register` cannot see: `TestRPCRefusesAnonymousCallers` in `cmd/server` posts with the internal secret but no session to every method of every service in the registry, and fails when one answers anything but 401 under `/rpc` or exists anywhere else. Before the interceptors, `Mux.ServeHTTP` runs the internal-secret check (see "Who is calling"). The interceptors, outermost first:

1. `failures` turns a panic into an error, writes one `"event":"rpc.error"` line (README, "When something breaks") and decides what the client reads. A message reaches it only when `Refuse(code, message)` built it or it is protovalidate's violations. Any other Connect error keeps its code and shows "Request failed.", because a handler may wrap a driver error in NotFound. Anything that is not a Connect error, and Internal, Unknown or DataLoss errors, show "Internal server error.". The log line keeps the raw message.
2. `requireAccess` denies by default. It reads the method's access option and the caller from `Config.Authenticate`. With no `Authenticate` everyone is anonymous, so nothing answers. The messages are the ones `trpc.ts` sends. It puts the caller in the context for the handler (`rpc.CallerFrom`).
3. `connectrpc.com/validate` enforces protovalidate rules and answers `invalid_argument` with the violations.

Bodies over 5 MB are refused, and request compression is off: connect-go inflates the rest of an oversized gzip body just to report its size, so a 4.5 MB body would cost gigabytes of CPU before any interceptor runs. The services sit under `/rpc`, outside `/api/backend`, the cron paths and the Discord path, the only prefixes the public rewrites send here, so only a caller on the private binding reaches them. P2's root `vercel.toml` must keep it so: no rewrite `source` may match `/rpc` or `/rpc/...`. If one ever did, the internal secret below would still turn an outside caller away.

`internal/rpc/access.golden` lists every method of `buzz.v1` with its level. A test fails when it is stale: run `go test ./internal/rpc -update` and review the diff, because a lowered level is a security change.

The first message with a protovalidate rule needs three things beyond the annotation, found by trying it: `deps: [buf.build/bufbuild/protovalidate]` in `buf.yaml` (then `buf dep update`), `disable: [{module: buf.build/bufbuild/protovalidate}]` under `managed` in `buf.gen.yaml` so Go keeps protovalidate's own package, and `include_imports: true` on the `protoc-gen-es` plugin so `buf/validate/validate_pb.ts` is generated.

`createBackendClient(service, { baseUrl, internalSecret, cookie })` in `packages/contract/src/client.ts` is the TypeScript side: JSON over fetch to `<baseUrl>/rpc`, with the two headers below.

## Who is calling

Auth.js stays in Next: Google sign-in, account linking and the `buzz_session` rows. The Go service only reads them. Next sends two headers on every call, and `internal/auth` checks both.

| Header | Holds | Checked by |
| --- | --- | --- |
| `x-buzz-internal` | `BACKEND_INTERNAL_SECRET`, at least 32 characters | `Mux.ServeHTTP`, before the request is routed or its body read |
| `x-buzz-session` | the Auth.js session cookie's value: `__Secure-authjs.session-token` in production, `authjs.session-token` otherwise | `Sessions.Authenticate`, from the access interceptor |

**The secret.** `auth.Internal` compares SHA-256 digests in constant time. A secret that is unset or under 32 characters passes nothing, so a deployment that forgot it refuses every call, and the server logs that at startup. A refused call is 401 `unauthenticated` "Internal secret required." and one `rpc.error` warn line. Whitespace around the secret is dropped on both sides, because a variable saved with a trailing CRLF would not match what fetch sends. Set it for Production and Preview (a preview calls its own backend, so the two may differ), and rotate it by changing the value and redeploying.

**The session.** `Sessions.Authenticate` runs one query per call (`db/queries/buzz/session.sql`): the session joined to its user, where `expires > now()`. No row, an expired row or no header is anonymous, which the access interceptor answers with 401 `unauthenticated` "UNAUTHORIZED". The role is read from the user row each time, not copied into the session, so a demotion, or `member.revokeSessions` deleting the rows, takes effect on the very next call. A database error is an error, never anonymous. The token is a credential: it goes to that query and is not logged or wrapped in an error. Go never extends a session; Auth.js does, when the member next loads a page.

**The caller.** `requireAccess` stores the caller in the context, and a handler reads it with `rpc.CallerFrom`. A member method takes the user from there and from nowhere else, and `TestMemberRequestsCarryNoUserID` fails when the request of a `MEMBER` method has a `user_id` field. `AuthService.Whoami` returns the caller's id, email, name and role.

**On the Next side**, build the client once per request, from that request's `Cookie` header and `env.BACKEND_INTERNAL_SECRET`, in server code only. Nothing calls it yet.

## Run it

From `sites/backend`, or through `bun run --cwd sites/backend <script>`:

| Script | Runs |
| --- | --- |
| `dev` | `go run ./cmd/server` |
| `typecheck` | `go vet ./... && go build ./...` |
| `lint` | `go tool -modfile=tools/go.mod golangci-lint run` |
| `test` | `go test -short ./...`, which skips the database tests |
| `test:db` | `go test -count=1 ./...`; the database tests need `TEST_DATABASE_URL` and skip without it |

`bun run check` from the repo root runs `lint`, `typecheck`, `test` and `test:db` here through turbo (inputs and env in `sites/backend/turbo.json`). The `go` job in `.github/workflows/ci.yml` runs the same checks with `-race` on tests against a Postgres 17 service, then `go tool -modfile=tools/go.mod govulncheck ./...`, then the two freshness checks below. `go test -race` needs cgo, so on Windows point `CC` at a 64-bit gcc.

## The database layer

Drizzle owns the DDL until the goose cut-over, so the Go side reads a derived copy.

| Path | What it is |
| --- | --- |
| `db/schema/buzz.sql`, `db/schema/bot.sql` | `pg_dump` of a database both Drizzle migrators have run on. Derived: never edit |
| `cmd/buzzctl` | `buzzctl schema dump` writes those two files from `DATABASE_URL`, with the `pg_dump` in `PG_DUMP` (default `pg_dump`). It strips the dump's version lines and the random `\restrict` key, so the output is stable. It passes the password to `pg_dump` in `PGPASSWORD`, never in its arguments (under `docker exec`, with `-e PGPASSWORD`). Dump with Postgres 17 |
| `sqlc.yaml`, `db/queries/buzz` | sqlc (pgx/v5) turns the queries into `internal/db/buzz`. Generate with `CGO_ENABLED=0 go tool -modfile=tools/go.mod sqlc generate` |
| `internal/db` | `Connect`: a pgxpool of at most 5 connections, idle 10 s, dial 5 s, on the Neon `-pooler` host (`PoolerURL` ports `packages/db/src/pooled-url.ts`). `Check` is `SELECT 1` with a timeout. A remote host is reached only over TLS that verifies the certificate: `sslmode=require` is upgraded (pgx reads it as encrypt without checking, node-postgres as verify-full) and a plaintext mode is refused |
| `internal/testdb` | `New(t)` returns a pool and URL on a database cloned from a template that holds `buzz.sql`, and drops it after the test. `Guard` refuses any `TEST_DATABASE_URL` whose primary or fallback host, as pgx parses it, is not localhost, 127.0.0.1, ::1 or a unix socket, that names neon.tech, or that sets `host`, `hostaddr`, `dbname`, `database` or `service` in its query |
| `internal/ratelimit` | `buzz_rate_limit`, same keys, windows and sweep as `packages/api/src/rate-limit.ts`. The test runs the TypeScript limiter in a second process against the same database |
| `internal/terms` | `terms.ts` and `periods.ts`, in Atlanta time with `time/tzdata` embedded |
| `internal/aggregates` | `asInt` and `asDate` for what pgx returns from `sum`, `count`, `min` and `max`. The expressions stay in SQL |
| `internal/db/bot`, `db/queries/bot` | the Discord bot's database layer, see below |

After a Drizzle migration, regenerate the dumps. With a disposable Postgres 17 in `DATABASE_URL`, from the repo root:

```
bun run db:migrate
bun run --cwd sites/discord-bot db:migrate   # the discord_bot schema must exist first
cd sites/backend && go run ./cmd/buzzctl schema dump
```

CI runs the same steps on a fresh database and fails on a diff. It also fails when `sqlc generate` leaves one.

**Why `QueryExecModeCacheDescribe`.** pgx's default mode makes named prepared statements, and Neon's pooler is PgBouncer in transaction mode, which can hand the next transaction a different server connection. This mode caches only each statement's types and sends the query itself unnamed, in one round trip once cached. It does not depend on A9 below, which stays unproven.

**Drizzle migration 0020** gave the 37 columns that had a TypeScript-only `$defaultFn` (14 `crypto.randomUUID()` ids and 23 `new Date()` timestamps) SQL defaults, `gen_random_uuid()::text` and `now()`, so an insert from Go gets the same kind of value as one from Drizzle. Drizzle keeps its `$defaultFn` and prefers it, so TypeScript inserts are unchanged. That also keeps them off PGX's engine, which cannot yet run a multi-row `INSERT ... VALUES (DEFAULT), (DEFAULT)` on `gen_random_uuid()`. `$onUpdate` has no SQL form without a trigger, so every Go `UPDATE` sets `updatedAt = now()` itself.

## The bot's database layer

`internal/db/bot` ports `sites/discord-bot/src/db`: every statement the bot sends to the `discord_bot` schema, as the `bot_app` role. Nothing else may name that schema. depguard keeps other packages from importing it (only `internal/bot` and `cmd` may, and it may not import `internal/db/buzz`), and `TestOnlyThisPackageNamesTheBotSchema` fails on any other Go file that writes `discord_bot`.

- `bot.Open(ctx, url)` builds the pool from `DISCORD_BOT_DATABASE_URL`, through `db.Connect`, so it has the same limits and exec mode as buzz's. `Store` wraps it with a deadline: 8 s, or `InteractionDeadline` (2.2 s) for a handler Discord is waiting on.
- Every write goes through `transact` (`write` for a single statement, such as an interaction claim) and every read through the pool. `transact` runs the write in one transaction at the default isolation, read committed, which the task quotas need. It sets `SET LOCAL statement_timeout`, `idle_in_transaction_session_timeout` and `transaction_timeout` (Postgres 17) to the deadline, so the server cancels a slow statement, ends a transaction the caller left idle and bounds the whole of it, and its locks go. A COMMIT already sent gets up to two seconds more; a caller told `Unavailable` may still have had that one reply lost. `transaction_timeout` is set only when the connection reports server 17 or later; `docs/SETUP.md` requires 17 of the bot's database, and production runs 18. The lock order is in the package comment.
- Failures are `*bot.Error`: a category and a SQLSTATE, never the driver's message. `errors.As` reads them.
- The database has no triggers, so `updateRecorded` does what they did around an update of the seven tracked tables: it locks the rows in key order, keeps each old row in `row_versions`, moves `updated_at` only when something else changed, and refuses what the triggers refused (a deleted row brought back, a closed event reopened, a change under a closed or deleted event, an unknown time zone). Its table, column and where text come from the caller's code; only values are bound.
- `testdb.NewBot(t)` clones a database built from `db/schema/bot.sql` by `migration_owner` and returns the superuser's pool and one logged in as `bot_app`. It makes the roles as the bot's migration does (the three `ALTER ROLE ... SET` defaults included) and gives `bot_app` `BOT_APP_PASSWORD`, or a fixed one for a throwaway server. Roles are cluster-wide.
- The tests port `test/db` (access-layer, db-rules, history-and-rules, error-codes, schema-isolation, config-writes) and `test/db-concurrency`. Each case names its TypeScript source in a `// ports:` comment. What waits for the code it exercises (tasks, events, steps, reminders: P27 to P29) is listed in the PR. `.github/workflows/discord-bot-db.yml` runs the package on Postgres 17 as `bot_app`, after the TypeScript concurrency suite.

## Assumptions to prove

The plan rests on these. Each stays unproven until the Vercel Services spike runs in a scratch project with a root `vercel.toml`.

- [ ] A1. "project root" for `go.mod` means the service root (`sites/backend`). Unproven, P1 spike.
- [ ] A2. A Go service can be the target of a binding. Unproven, P1 spike.
- [ ] A3. Top-level `crons` reach a service through the top-level rewrites. Unproven, P1 spike.
- [ ] A4. A per-service `functions` `maxDuration` applies to the Go service. Unproven, P1 spike.
- [ ] A5. After the Go handler flushes a `Content-Length` response, Discord and curl on HTTP/1.1 and HTTP/2 get the whole reply while the handler keeps working, and the instance is not frozen until the handler returns. Unproven, P1 spike.
- [ ] A6. Both services share environment variables, and it is unknown whether they can be scoped per service. Unproven, P1 spike.
- [ ] A7. Where `regions`, `bunVersion` and `env` go in services mode, and whether the Next functions keep the Bun runtime. Unproven, P1 spike.
- [ ] A8. Vercel's builder fetches go1.27.4. Unproven, P1 spike.
- [ ] A9. The Neon pooler works with pgx statement caching. Unproven, P1 spike.
- [ ] A10. With the project's Root Directory at the repo root, the frontend's Bun workspace install still works. Unproven, P1 spike.
- [ ] A11. `/` stays a CDN HIT after the move to services. Unproven, P1 spike.
- [ ] A12. A cold Go start plus a Neon compute wake fits Discord's 3 second limit. Unproven, P1 spike.
