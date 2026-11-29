# Go backend

`sites/backend` is a Go service that will replace the TypeScript backend (`packages/api`, `packages/mcp`, the bot) one router at a time. Today it has three routes, the RPC mount, which answers only the Next app and a signed-in member or officer (`Whoami`, and the officer reads of `AuditService` and `ChapterService`), and the database layer. Vercel does not run it. The deployed project still builds `sites/web` alone.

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

## The facade

`packages/api/src/backend` lets the tRPC procedures hand a call to Go without the web changing. `GO` is empty, so TypeScript serves every call. `SHADOW` lists the queries of the routers that have landed (`audit.log`, `audit.ledger`, `chapter.*`): TypeScript still answers them, and a shadow call to a Go that is not configured writes nothing.

| File | What it does |
| --- | --- |
| `routing.ts` | `GO` and `SHADOW`, two pattern lists in git (`event.getById`, `event.*` or `*`). `BUZZ_FORCE_TS`, a comma separated list of the same patterns, sends matches back to TypeScript, and needs a redeploy. `NEVER_SHADOW` names the queries that write |
| `forward.ts` | `SERVICES` (the Go service behind each tRPC router, one line per router PR), `callGo`, and `shadow` |
| `legacy.ts` | the two-way map between messages and the procedures' own shapes, and the error map |
| `diff.ts` | how two answers are compared |

`backendMiddleware` in `trpc.ts` runs first on every procedure. For a path in `GO` it answers from Go and skips the rest, including the input parser and the session check, because Go validates and authenticates for itself. A router's PR checks that Go's access level for each method is the one its TypeScript builder had (`tests/api/backend-routing.test.ts`). For a query in `SHADOW`, TypeScript answers, and then `ctx.defer` (Next's `after`) asks Go the same thing and compares. A path in both lists goes to Go. Where there is no `defer` (tests, scripts) the comparison runs in place.

**A shadow call cannot write.** Mutations are never shadowed, and neither is a query in `NEVER_SHADOW` (rate-limit tokens, audit rows, the lazy election flips), because two writers would write twice. That list is checked by reading each query's body, which cannot see a write made through a helper, so the guarantee is Postgres's. A shadow call carries `x-buzz-shadow: 1`. `rpc.SplitShadow` gives it to a second stack, mounted by `mountRPC` with `registerServices` run for it too, whose pool (`db.ConnectReadOnly`) starts every connection with `default_transaction_read_only = on`. A write on it fails with SQLSTATE 25006. That pool takes the direct endpoint as written, because a pooler (PgBouncer in transaction mode) refuses the startup setting or shares the session, and refuses a `-pooler` host. A service that reads the database must be built from its stack's own pool in `registerServices`, never from one it holds elsewhere. If the read-only pool cannot open, shadow calls answer 503 and live calls are unaffected. Both stacks check the internal secret first, and the header can only make a call more restricted. The parity harness calls Go this way for a `readOnly` case.

**Shadow is a sample.** It compares signed-in calls only, and at most 60 a minute for each procedure on each instance, with 5 s for Go to answer.

Next reaches Go with `PRIVATE_API_URL` (the service binding, which must be http or https) and `BACKEND_INTERNAL_SECRET`. Neither is set anywhere yet. With them missing, a `GO` call fails with `SERVICE_UNAVAILABLE`. A shadow call that cannot reach Go (not configured, refused, timed out) writes no row, because a Go that is down would add a write to every request; it is counted in memory and logged as `parity.unreached` at most once a minute.

**Legacy shape.** Go's answer is converted to what the procedure returned: a `Timestamp` is a `Date`, an enum is its name without the enum's prefix (`ROLE_ADMIN` is `"ADMIN"`), a `Struct`, `Value` or `ListValue` is the JSON it holds, and a field that is not set, or an enum at its `*_UNSPECIFIED` zero, is `null`. A procedure's input is converted the other way. Conversion reads the message descriptors, so a new service needs no code here. A message with a `oneof` is refused until one is needed.

**Errors.** A Connect code becomes the `TRPCError` code `rpc/errors.go` came from (`InvalidArgument` is `BAD_REQUEST`, `PermissionDenied` is `FORBIDDEN`, and so on). The message passes through only for the codes the service writes for a caller to read. For the rest it is the code, because a refused connection names the private host and connect-es writes Internal errors of its own. A refused `BACKEND_INTERNAL_SECRET` is `SERVICE_UNAVAILABLE`, not a signed-out member's `UNAUTHORIZED`. Anything that throws while converting is `INTERNAL_SERVER_ERROR` with a message of its own. protovalidate's violations arrive as a `buf.validate.Violations` detail, which connect-go also writes as JSON under `debug`, and become a `ZodError`, so `error.data.zodError` keeps working.

**`buzz_parity_diff`** (Drizzle 0021) records what shadow mode finds, one row per distinct difference with a count, so a call that always differs adds no rows. A row has the procedure `path`, a `kind` (`output` or `error`), the sorted `fields` that differ (`items[].startsAt`; array positions are `[]`, and a key that is not a plain identifier is `{}`), `count`, `firstSeenAt`, `lastSeenAt` and the last caller's `userId`. It never holds a value, so it holds nothing a member wrote. Hobby keeps logs for an hour, which is why this is a table. An empty table says nothing was different, not that anything was asked: check that the procedure had calls before counting a quiet soak.

```sql
select path, kind, fields, count, "lastSeenAt" from buzz_parity_diff order by "lastSeenAt" desc;
```

## The parity harness

`tests/parity` runs a procedure as TypeScript and as the real Go server, each on its own copy of one seeded database, and compares what they answered and what they left in every `buzz_*` table. `bun run parity` runs it; the `parity` job in `ci.yml` does too. It needs the Go toolchain and a disposable local Postgres in `TEST_DATABASE_URL` (the repo's guard refuses anything else, and a URL whose query sets `host`, `dbname` and the like). Without `PARITY=1`, which the script sets, its tests skip. The Go server it starts gets only the environment it needs.

For each case the harness clones `parity_work` from a template that holds `db/schema/buzz.sql` and a few signed-in members, runs the case's `seed`, runs the TypeScript side on the real `appRouter` (with `BUZZ_FORCE_TS=*`, so a path in `GO` is not sent to Go), snapshots the tables, drops the database (`DROP DATABASE ... WITH (FORCE)`), clones it again, seeds it again, starts the Go server on it, calls Go through `callGo` (so the legacy conversion is under test too) and snapshots again. Ids and instants are replaced by placeholders before comparing, because two runs draw different ones; ids are numbered by where they appear, so a reference from one row to another stays a reference. The comparison covers the answer, the error code and message, and every table. That is more than the plan's declared tables, so a write nobody declared shows too.

A case is in `tests/parity/cases.ts`: who calls (`as`), the path, the input, an optional `seed` and an optional `ts` (the procedure on the real router when absent). A procedure in `GO` or `SHADOW` needs one, and `tests/api/backend-routing.test.ts` fails without it. A query in `SHADOW` needs its cases `readOnly`: the harness then checks, for each side, that no table differs from the seeded copy (`writes`), which `rows` cannot show when both sides write the same thing, and calls Go as a shadow call. The harness builds Go with `-tags parity`, which fixes the clock the services read at `PARITY_NOW` (`clock_parity.go` in `cmd/server`). A case whose figures depend on the time seeds its rows around that instant and runs the procedure with `viaRouterAt` (`tests/parity/cases/clock.ts`), which freezes TypeScript's clock to it; `tests/parity/clock.test.ts` keeps the two instants equal.

`auth.whoami` has no tRPC procedure, so its TypeScript side is a tiny router in the case: the real `protectedProcedure` over the session as Auth.js hands it to `auth()`.

## The services

| Service | Methods | Access | Port of | Code |
| --- | --- | --- | --- | --- |
| `AuthService` | `Whoami` | MEMBER | `trpc.ts` | `internal/auth` |
| `AuditService` | `Log`, `Actors`, `Ledger` | OFFICER | `routers/audit.ts` | `internal/rpc/audit` |
| `ChapterService` | `Overview`, `Attendance`, `Turnout` | OFFICER | `routers/chapter.ts` | `internal/rpc/chapter` |

How a service is written, as `audit` and `chapter` do it:

- **Names.** Every message of `buzz.v1` lands in one Go package, so a request or response carries its service's name (`AuditServiceLogRequest`), and a method that returns a list wraps it in a message (`AuditServiceActorsResponse.actors`).
- **SQL.** A fixed query is a sqlc file in `db/queries/buzz` (`chapter.sql`), its figures cast to `int` in SQL so they scan as `int32` and an overflow is an error. A query whose filters are optional is hand-written pgx: `audit.filter` joins fragments written in `audit.go`, and a value from a request is only ever a `$n` parameter (`TestFilterBindsEveryValue`).
- **Clock and instants.** A service that reads the clock takes it as a `func() time.Time` (`chapter.New(pool, now)`), reads it once per call and binds that one instant to every query. `internal/jstime` cuts instants to whole milliseconds, which is all a JavaScript `Date` holds: bound to a query, or answered as a `Timestamp`, a finer instant would differ from the TypeScript answer.
- **Enums.** The TypeScript names that are not `UPPER_CASE` words (an audit action `member.set_role`, a points source `check_in`, a period `30d`) are `string` fields held to their list by a protovalidate `in` rule, not enums: the facade turns an enum into its name without the prefix (`ROLE_ADMIN` into `"ADMIN"`), so an enum would come back as `MEMBER_SET_ROLE`. `tests/contract/audit-enums.test.ts` fails when a list in the proto differs from `AUDIT_ACTIONS`, `POINTS_SOURCES` or `Period`, so a feature that adds an audit action edits `audit.proto` in the same PR.
- **Tests.** `internal/rpc/rpctest` serves a service through the real `rpc.Mux` with a role chosen by the client, so a test passes the access check and validation as a call does. Build the service on a nil pool to prove a refused call never reaches a query.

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
| `internal/db` | `Connect`: a pgxpool of at most 5 connections, idle 10 s, dial 5 s, on the Neon `-pooler` host (a direct connection also starts with `statement_timeout = 10s`; the pooler refuses a startup parameter, so there the owner sets it on the role: `ALTER ROLE <role> SET statement_timeout = '10s'`) (`PoolerURL` ports `packages/db/src/pooled-url.ts`). `Check` is `SELECT 1` with a timeout. A remote host is reached only over TLS that verifies the certificate: `sslmode=require` is upgraded (pgx reads it as encrypt without checking, node-postgres as verify-full) and a plaintext mode is refused |
| `internal/testdb` | `New(t)` returns a pool and URL on a database cloned from a template that holds `buzz.sql`, and drops it after the test. `Guard` refuses any `TEST_DATABASE_URL` whose primary or fallback host, as pgx parses it, is not localhost, 127.0.0.1, ::1 or a unix socket, that names neon.tech, or that sets `host`, `hostaddr`, `dbname`, `database` or `service` in its query |
| `internal/ratelimit` | `buzz_rate_limit`, same keys, windows and sweep as `packages/api/src/rate-limit.ts`. The test runs the TypeScript limiter in a second process against the same database |
| `internal/terms` | `terms.ts` and `periods.ts`, in Atlanta time with `time/tzdata` embedded |
| `internal/aggregates` | `asInt` and `asDate` for what pgx returns from `sum`, `count`, `min` and `max`. The expressions stay in SQL |

After a Drizzle migration, regenerate the dumps. With a disposable Postgres 17 in `DATABASE_URL`, from the repo root:

```
bun run db:migrate
bun run --cwd sites/discord-bot db:migrate   # the discord_bot schema must exist first
cd sites/backend && go run ./cmd/buzzctl schema dump
```

CI runs the same steps on a fresh database and fails on a diff. It also fails when `sqlc generate` leaves one.

**Why `QueryExecModeCacheDescribe`.** pgx's default mode makes named prepared statements, and Neon's pooler is PgBouncer in transaction mode, which can hand the next transaction a different server connection. This mode caches only each statement's types and sends the query itself unnamed, in one round trip once cached. It does not depend on A9 below, which stays unproven.

**Drizzle migration 0020** gave the 37 columns that had a TypeScript-only `$defaultFn` (14 `crypto.randomUUID()` ids and 23 `new Date()` timestamps) SQL defaults, `gen_random_uuid()::text` and `now()`, so an insert from Go gets the same kind of value as one from Drizzle. Drizzle keeps its `$defaultFn` and prefers it, so TypeScript inserts are unchanged. That also keeps them off PGX's engine, which cannot yet run a multi-row `INSERT ... VALUES (DEFAULT), (DEFAULT)` on `gen_random_uuid()`. `$onUpdate` has no SQL form without a trigger, so every Go `UPDATE` sets `updatedAt = now()` itself.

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
