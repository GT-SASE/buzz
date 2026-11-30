# Go backend

`sites/backend` is a Go service that will replace the TypeScript backend (`packages/api`, `packages/mcp`, the bot) one router at a time. Today it has three routes, the RPC mount, which answers only the Next app and only a signed-in member (`AuthService.Whoami`, and the notification, resume, committee, page, announcement, headshot, mentorship and election services, the first routers ported), and the database layer. Vercel does not run it. The deployed project still builds `sites/web` alone.

## What exists

The module is `github.com/GT-SASE/buzz/sites/backend`. Its dependencies are connect-go, protobuf-go and `connectrpc.com/validate` (which pulls in protovalidate), all for the RPC layer, and pgx for the database.

| Route | Answer |
| --- | --- |
| `GET /api/backend/version` | JSON `{"version", "commit"}` |
| `GET /healthz` | `200 ok` |
| `POST /rpc/<package>.<Service>/<Method>` | a Connect call, see below |
| `POST /internal/discord/interactions`, `POST /internal/discord/deferred` | the Discord bot's two internal routes, which answer only the TypeScript front, see "The bot's endpoint" |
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

A message with a protovalidate rule needs three things beyond the annotation, which `NotificationService.Save` did first: `deps: [buf.build/bufbuild/protovalidate]` in `buf.yaml` (then `buf dep update`, which writes `buf.lock`), `disable: [{module: buf.build/bufbuild/protovalidate}]` under `managed` in `buf.gen.yaml` so Go keeps protovalidate's own package, and `include_imports: true` on the `protoc-gen-es` plugin so `buf/validate/validate_pb.ts` is generated. A switch that must be sent is `optional bool` with `(buf.validate.field).required = true`: a plain `bool` cannot tell false from absent.

Every message of every service is in package `buzz.v1`, so a request or response is named `<Service><Method>Request` (`ResumeServiceMineRequest`), or two services with a `Mine` would collide. A request that must not name a member has no `user_id`; one an officer sends names the member `member_id`.

## Services

A router becomes a package `internal/rpc/<service>` that implements the generated handler and is mounted in `cmd/server/rpc.go`. Each ports one TypeScript router, row for row.

| Service | Package | Ports |
| --- | --- | --- |
| `NotificationService` | `internal/rpc/notification` | `routers/notification.ts` |
| `PageService` | `internal/rpc/page` | `routers/page.ts`, `page-slug.ts`, and what the page-image route writes |
| `ResumeService` | `internal/rpc/resume` | `routers/resume.ts`, and what the two resume route handlers do with the database |
| `AnnouncementService` | `internal/rpc/announcement` | `routers/announcement.ts` |
| `CommitteeService` | `internal/rpc/committee` | `routers/committee.ts` and `committee-cycle.ts` |
| `HeadshotService` | `internal/rpc/headshot` | `routers/headshot.ts`, `board.ts`, and what `/api/portal/headshot` stores |
| `MentorshipService` | `internal/rpc/mentorship` | `routers/mentorship.ts`: the member's calls (`mine`, `expressInterest`, `withdraw`, `groups`, `myGroup`, `joinGroup`, `leaveGroup`) and the officer's (`list`, `semesters`, `setStatus`, `awardPoints`, `createGroup`, `carryForwardGroups`, `updateGroup`, `deleteGroup`, `assignGroup`, `awardGroupPoints`) |
| `ElectionService` | `internal/rpc/election`, `internal/election` | `routers/election.ts`: the member's calls (`current`, `nominate`, `withdrawNomination`, `vote`), and `election-flow.ts`, the phase flow (`advanceElection`, `runScheduledFlips`). The officer's calls join this service |
| `EventService` | `internal/rpc/event` | the reads of `routers/event.ts` (`listAll`, `getById`, `exportAttendance`, `myEvents`, `myStats`, `myRsvps`, `rsvpState`, `upcoming`, `peek`, `home`) and `attendance.ts`; the writes join it later |

What a port keeps and what it reuses:

- **Messages for callers.** `rpc.Refuse(code, message)` for any text a member reads, with the TypeScript's own words ("Resume not found."). A bare error shows as "Request failed." or "Internal server error.".
- **Rate limits.** `ratelimit.Limiter.Assert(ctx, key, ratelimit.X)` takes the limit of `rate-limit.ts` under its key (`resume-upload:<id>`, `notification-prefs:<id>`), so the TypeScript and Go routers count into one row while a router is moving.
- **Audit rows and the points ledger.** `audit.Record(ctx, queries, entry)` is `recordAudit`, and `audit.RecordPoints(ctx, queries, entry, userIDs...)` is `recordPoints` for one entry and any number of members: one signed `buzz_points_ledger` row each, in one statement. Both take the queries of the change's own transaction. `ResumeService.DownloadMember` writes `resume.download` before it returns the bytes, and a download that cannot be logged is not served.
- **Missing tables.** `db.IsUndefinedTable` is `isUndefinedTable`: where the TypeScript answers a default while a migration has not run, so does the Go.
- **JavaScript strings.** `jstext.Prefix` and `jstext.Trim` are `slice(0, n)` and `trim()`, for values that are stored. There are two lengths and a port must pick the right one. A zod `.min`, `.max` or `.length` on a string counts code points (zod 4 uses `codePointLength`: an emoji is 1), so a Go mirror of one calls `jstext.ZodLen`. TypeScript that reads `str.length` itself counts UTF-16 units (an emoji is 2), so a Go mirror of that calls `jstext.UTF16Len`; the page slug is the one case. A new limit starts from the TypeScript line it mirrors, and a parity case holds an emoji at the limit and one over it.
- **Stored bytes.** `buzz_resume."fileBytes"` is base64 text, as `Buffer.toString("base64")` writes it, so either backend reads what the other wrote. Next parses the multipart form and builds the download headers (`resumeDownloadHeaders`); the file's rules are in Go. A resume is sent over Connect JSON, where its bytes grow by a third, so the web checks the size before it calls: 2 MB is about 2.8 MB on the wire, under the 5 MB read limit, but a 4 MB file is not.
- **The page builder.** `buzz_page` is what is live and `buzz_page_version` is every save: one open draft per page is edited in place, a publish stamps it, a restore opens a version from an old one, and a slug change at publish leaves a `buzz_page_redirect` row that names the page, so chains are one hop. Every `UPDATE` of `buzz_page` sets `updatedAt` itself, where Drizzle's `` did. The zod limits of a page's text are checked in the handler, not by protovalidate, because they are written in JavaScript's terms: the title and description are trimmed first (`jstext.Trim`), and the title, description and body count code points as zod does (`jstext.ZodLen`, an emoji is 1). The slug is the exception: `pageSlugProblem` reads `slug.length` itself, so it counts UTF-16 units (`jstext.UTF16Len`, an emoji is 2). So a bad slug, title or body is `invalid_argument` with a sentence, where TypeScript answered a `ZodError`, and the page editor shows `error.message` either way. The reserved slugs are a copy of `RESERVED_PAGE_SLUGS` that `TestReservedSlugsMatchTypeScript` and `TestReservedSlugsTrackTheAppRouter` hold to the TypeScript list and to the route folders of `sites/web`.
- **Page images.** `PageService.UploadImage` is the write half of `POST /api/admin/page-image`: Next still decodes, scales and re-encodes with sharp, then sends the WebP bytes. The route took its upload token before sharp, so Next calls `ReserveImageUpload` first, which only counts the officer's hit under the route's key (`page-image:<id>`, 12 a minute) and answers `resource_exhausted` when it is over. `UploadImage` takes no token, so an upload costs one: it checks the size, the dimensions and the WebP header against what the table's CHECKs allow, computes the etag from the bytes and writes the row and the `page.upload_image` audit row in one transaction. The route must keep `sameOriginRejection` before any Go call, because both calls are the officer's own and a cross-site request could otherwise spend their tokens or store their upload. The route does not call either yet: it moves with the flip, and drops its own `takeToken` then so the key is not counted twice.
- **Board photos.** `HeadshotService.Upload` and `RemoveMine` are the write halves of `POST` and `DELETE /api/portal/headshot`: Next still decodes, scales and re-encodes with sharp, drops the board's cache, and sends the WebP bytes. The route took its upload token before sharp, so Next calls `ReserveUpload` first, which checks the seat and then counts the member's hit under the route's key (`headshot-upload:<id>`, 6 a minute), answering `resource_exhausted` when it is over. `Upload` checks the seat again and the WebP header and size, but takes no token, so an upload costs one. The route must keep `sameOriginRejection` before any Go call, because these calls are the member's own and a cross-site request could otherwise spend their tokens or replace their photo. The route does not call them yet: it moves with the flip, and drops its own `takeToken` then so the key is not counted twice. The board's seats (`board.ts`) are the latest published election's winners, and `/board/photo/[id]` stays in Next, reading SQL.
- **Kin points.** `awardPoints` and `awardGroupPoints` write the member's year total, their seat, the ledger rows (`kin_award`, `kin_group_award`, always positive, 1 to 50) and the audit row in one transaction, so there is one of each for each total that moved. They count under `mentorship-award:<officer>`, 30 a minute and one limit for both, after the input is checked and before the transaction, so a call that finds nobody still counts. An award is not idempotent: sending it twice awards twice, as the TypeScript does, and what keeps two at once from losing one is the row lock. A seat with no signup for the year is paid its seat points and has no total to move, so it gets no ledger row and is not in the audit row's count.
- **Lock order.** Every call, here and in the TypeScript router, that takes more than one of a group, a member's signup and their seat takes them in that order, and one that locks several signups takes them by member id. `leaveGroup` once deleted the seat and then updated the signup while `awardPoints` locked the signup and then the seat, and Postgres ended one of them with a deadlock (40P01). `awardGroupPoints` and `deleteGroup` lock the group, which also keeps anyone from joining or being placed while they run; `assignGroup` takes the early `FOR KEY SHARE` its foreign key would take at the insert, because `joinGroup` holds the group first. `withdraw` and `expressInterest` read the seat under the signup's lock. `TestLockOrder` runs the pairs at once and fails on a deadlock; `tests/integration/mentorship-lock-order.integration.test.ts` does the same for the TypeScript.
- **Kin groups.** A group's name (1 to 80) and description (up to 600) are trimmed and counted in code points by the handler, because protovalidate cannot trim; a blank description is stored as none. A name that exists in the semester in any letter case is `already_exists`. `carryForwardGroups` is one statement over last semester's groups, so two calls at once create each group once and only a call that created something writes the audit row. The officer's calls read the clock from `Service.now`, which a test of the school year and semester moves.
- **Banner links.** `AnnouncementService.Set` checks the link as `announcementHrefProblem` does: a site path or an `https` URL, and not `//host` or `/\host`, which a browser reads as a link to another site. Both backends refuse both, and `Set` writes its refusals with `rpc.Invalid`, so the facade makes the same `ZodError` of them as of zod's.
- **Event reads.** `EventService` has every read of the event router, and the writes are added to it. The check-in key (`buzz_event."checkInCode"`) is a bearer credential and no read sends it: no response message has a field for it (`TestNoMessageOfAReadHasAFieldForTheCheckInKey`), only `EventByCheckInKey`, which `Peek` uses to find the event a code names, selects it (`TestOnlyTheDoorLookupSelectsTheCheckInKey`), and `TestNoReadReturnsTheCheckInKey` searches what every read returns. The member reads take the member from `rpc.CallerFrom` alone. `ExportAttendance` takes `export-attendance:<id>` (5 a minute) before it looks the event up, and writes its `export.attendance` row before it returns the rows, so a download that cannot be logged is not served. `Peek` takes `check-in-peek:<id>` (10 a minute, `checkIn`'s limit). Both are in `NEVER_SHADOW`, and their parity cases are not `readOnly`.
- **The check-in code.** `internal/checkincode` is `check-in-code.ts` byte for byte, and its MAC key derives from `AUTH_SECRET`, so the Go service needs the same `AUTH_SECRET` as Next. `Peek` reads it on each call and, when it is unset and a code names an event, answers "Check-in is not configured on this deployment.", as the TypeScript does. One table of vectors (`checkincode_test.go`, `tests/api/check-in-code-vectors.test.ts`) pins both sides, so a code shown by one backend is accepted by the other. `Normalize` is `toUpperCase().replace(/[^A-Z0-9]/g, "")` with JavaScript's full case mapping (`ß` is `SS`), and `Peek` counts its code's length in code points, as zod does.
- **What an event read keeps.** Times of an event are compared in whole milliseconds, as a JavaScript Date is, and the service's own clock (`Service.now`) is cut to the millisecond too, so a cutoff it sends the database is the `Date.now()` the TypeScript sends. The `upcoming` rows are `EventUpcoming` and the `home` rows `EventHomeUpcoming`, because the home screen's rows never had `rsvpOpen` and an unset field reads as `null`, not as absent. The series and the waitlist answer empty when their table does not exist yet, as on a preview. A place in the waitlist counts the rows that joined at or before the member's own time. The TypeScript holds that time as a Date, so it counts a row stored with microseconds one short: the writes that join the waitlist must store milliseconds until the TypeScript is gone.

- **Elections and the secret ballot.** `internal/election` is the one way a phase changes, for an officer's button, the cron and the lazy flip alike (`Flow.Advance`, `Flow.RunScheduledFlips`). The election row is locked `FOR UPDATE` and every write that depends on the phase takes it `FOR SHARE`, so a nomination, a withdrawal or a ballot either lands before a flip or sees the new phase, and one with a closing time that has passed is refused before anything has moved the phase. `current` and `vote` run the flips first, which is why `election.current` is in `NEVER_SHADOW` and none of the four is shadowed. The announcement of a flip goes out after the commit, never in the transaction, through two seams the flow takes: an `Announcer` (what `notifyElectionPhase` is) and a `Defer` (Next's `after`). A notice never fails the call, and the send outlives the request that started it but not 10 s (`announceDeadline`), under the 15 s the facade waits. Neither seam is wired in `cmd/server`: with no `Announcer` nothing is announced, and with no `Defer` a send would be made in place, so a member's request would wait on mail. The election messages are still TypeScript's. TODO: `notify.Notifier` takes the announcement over (the copy, the opt-outs and the batches of `notifyElectionPhase`), and a `Defer` follows the deploy that proves a response can go out before the work ends (A5). The tests give the flow fakes that send nothing. A ballot is secret: `buzz_election_voter` says who voted and `buzz_election_ballot` says what was chosen, with no voter, no time and no value the voter row holds, and the vote writes the two in separate statements. Nothing reads them together, logs a vote or audits one, and closing an election rewrites its ballots in random order under new ids in one transaction, so a reader of the database cannot pair them by `xmin` or physical order either. The tests that hold this: `TestBallotsStoreWhatWasChosenWithNoVoter` (the columns, the rows), `TestAVoteWritesVoterAndBallotWithNoValueInCommon` (the statements and arguments of a vote, read off the wire), `TestNoQueryJoinsVoterToBallot` (no query file or hand-written statement names both tables), `TestVotingLeavesNoTraceInTheLogOrTheAudit` and `TestBallotShuffleAtClose`. Voting takes `election:<id>` at 20 a minute, the key `ELECTION_ACTION_LIMIT` uses. A nomination's statement is trimmed and held to 1000 code points in the handler, with `rpc.Invalid`, because the schema cannot say it.

Tests of a service run the real Mux through `internal/rpc/rpctest`: `Start` mounts the handlers, `As(id, role)` sends a call as a member created with `User`, and `Post` sends a body a generated client cannot, such as a field of the wrong type. A test names its cases as the TypeScript test does and carries a `// ports:` line.

### Committee, email and the channel post

`CommitteeService` answers flat, as the procedures return the row (`TestFlatResponsesHaveEveryField` keeps the repeated fields in step), and keeps the keys of `committee-apply:<id>` and `export-committee:<id>` and the audit rows `committee.set_status` and `export.committee`.

| Path | What it is |
| --- | --- |
| `internal/mail` | Gmail over SMTP (implicit TLS on 465, AUTH PLAIN), from `GMAIL_USER` and `GMAIL_APP_PASSWORD`, with `MAIL_REPLY_TO`. Unset account means not sent, never an error. `Transport` is the seam: tests use a fake, and `TestSMTPTransportSpeaksSMTP` talks to a server on localhost |
| `internal/notify` | what the chapter sends on its own: the committee decision email and the Discord channel post (`NOTIFY_DISCORD_WEBHOOK_URL`), and `OptedOutOf`, who switched an optional email off. It returns the `Notice` counts, logs a failure without the webhook URL, and does not fail the call. The event, waitlist and election messages port with their routers |

The variables are read once at start-up, as Vercel only changes them with a deploy. A handler calls `notify` after its transaction commits, never inside it, and the send outlives a cancelled request but not 10 s (`sendTimeout`), which stays under the 15 s the facade waits for Go (`GO_TIMEOUT_MS`): a call that has committed does not time out on its email. No test reaches a mail server or Discord: the mailer's transport and the webhook's HTTP client are fakes, and the one SMTP test dials 127.0.0.1. `registerServices` takes the notifier: the live stack's is the environment's, and the shadow stack is given none (`TestOnlyTheLiveStackIsGivenANotifier`), so it has no mailer and no webhook besides its read-only pool.

zod trims text before it counts it, in code points, and checks fields against each other, which protovalidate cannot say. `committee/apply.go` does those checks and answers with the same `buf.validate.Violations` detail, field by field in the order zod reports them. The rules protovalidate can say stay in the `.proto`.

An INSERT fills `"updatedAt"` as well as an UPDATE: Drizzle's `$onUpdate` runs on insert for a column with no default, which the parity harness showed. `db/queries/queries_test.go` reads every query file and `packages/db/src/schema.ts`, and fails on an UPDATE (set from `now()` or a parameter), or an INSERT where the column can be NULL, into a table whose Drizzle `updatedAt` has `$onUpdate` that leaves it out. Not every `updatedAt` has one: `buzz_page_version`'s is set by hand.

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

`packages/api/src/backend` lets the tRPC procedures hand a call to Go without the web changing. Nothing is turned on: `GO` and `SHADOW` are empty, so every call runs as before, and `forward.ts` is not even loaded.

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

**Legacy shape.** Go's answer is converted to what the procedure returned: a `Timestamp` is a `Date`, an enum is its name without the enum's prefix (`ROLE_ADMIN` is `"ADMIN"`), a `Struct`, `Value` or `ListValue` is the JSON it holds, and a field that is not set, or an enum at its `*_UNSPECIFIED` zero, is `null`. A procedure's input is converted the other way, and a message whose only field is a list is what an array is in a request (`CommitteeIdList`), so a list that is sent and empty differs from one left out. Conversion reads the message descriptors, so a new service needs no code here. A message with a `oneof` is refused until one is needed. Two options in `options.proto` keep a procedure's old shape where a message cannot. `legacy_result = "<field>"` on a response message says that one field is the whole answer, because a message is neither null nor a list: a repeated field is the array, a message or optional field that is not set is `null`, and one that is set is its converted value (`ResumeServiceMineResponse` names `resume`). Only the response itself is read this way, never a message nested in it, and a name that is not a field of the message throws; `tests/api/backend-legacy-options.test.ts` checks every message of the contract. `legacy_lowercase = true` on an enum marks one whose procedure values are lowercase (`"submitted"`): its bare value names are lowercased on the way out and uppercased on the way in. Both are for the facade only and go when it does.

**Errors.** A Connect code becomes the `TRPCError` code `rpc/errors.go` came from (`InvalidArgument` is `BAD_REQUEST`, `PermissionDenied` is `FORBIDDEN`, and so on). The message passes through only for the codes the service writes for a caller to read. For the rest it is the code, because a refused connection names the private host and connect-es writes Internal errors of its own. A refused `BACKEND_INTERNAL_SECRET` is `SERVICE_UNAVAILABLE`, not a signed-out member's `UNAUTHORIZED`. Anything that throws while converting is `INTERNAL_SERVER_ERROR` with a message of its own. protovalidate's violations arrive as a `buf.validate.Violations` detail, which connect-go also writes as JSON under `debug`, and become a `ZodError`, so `error.data.zodError` keeps working.

**`buzz_parity_diff`** (Drizzle 0021) records what shadow mode finds, one row per distinct difference with a count, so a call that always differs adds no rows. A row has the procedure `path`, a `kind` (`output` or `error`), the sorted `fields` that differ (`items[].startsAt`; array positions are `[]`, and a key that is not a plain identifier is `{}`), `count`, `firstSeenAt`, `lastSeenAt` and the last caller's `userId`. It never holds a value, so it holds nothing a member wrote. Hobby keeps logs for an hour, which is why this is a table. An empty table says nothing was different, not that anything was asked: check that the procedure had calls before counting a quiet soak.

```sql
select path, kind, fields, count, "lastSeenAt" from buzz_parity_diff order by "lastSeenAt" desc;
```

## The parity harness

`tests/parity` runs a procedure as TypeScript and as the real Go server, each on its own copy of one seeded database, and compares what they answered and what they left in every `buzz_*` table. `bun run parity` runs it; the `parity` job in `ci.yml` does too. It needs the Go toolchain and a disposable local Postgres in `TEST_DATABASE_URL` (the repo's guard refuses anything else, and a URL whose query sets `host`, `dbname` and the like). Without `PARITY=1`, which the script sets, its tests skip. The Go server it starts gets only the environment it needs.

For each case the harness clones `parity_work` from a template that holds `db/schema/buzz.sql` and a few signed-in members, runs the case's `seed`, runs the TypeScript side on the real `appRouter` (with `BUZZ_FORCE_TS=*`, so a path in `GO` is not sent to Go), snapshots the tables, drops the database (`DROP DATABASE ... WITH (FORCE)`), clones it again, seeds it again, starts the Go server on it, calls Go through `callGo` (so the legacy conversion is under test too) and snapshots again. Ids and instants are replaced by placeholders before comparing, because two runs draw different ones; ids are numbered by where they appear, so a reference from one row to another stays a reference. The comparison covers the answer, the error code and message, and every table. That is more than the plan's declared tables, so a write nobody declared shows too.

A case is in `tests/parity/cases.ts`: who calls (`as`), the path, the input, an optional `seed` and an optional `ts` (the procedure on the real router when absent). A procedure in `GO` or `SHADOW` needs one, and `tests/api/backend-routing.test.ts` fails without it. A query in `SHADOW` needs its cases `readOnly`: the harness then checks, for each side, that no table differs from the seeded copy (`writes`), which `rows` cannot show when both sides write the same thing, and calls Go as a shadow call. Go's `-tags parity` fixed clock is not built yet: the harness builds with the tag, and the first procedure that reads the clock adds the files that fix it and freezes the TypeScript side to the same instant.

The committee cases cut their cycles from the real clock, a week either side of now, because both sides run seconds apart; the `-tags parity` fixed clock is still not built. A case that could email (`setStatus`) unsets the mail variables on the TypeScript side, as the Go server has none.

`auth.whoami` has no tRPC procedure, so its TypeScript side is a tiny router in the case: the real `protectedProcedure` over the session as Auth.js hands it to `auth()`.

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

**Drizzle migration 0020** gave the 37 columns that had a TypeScript-only `$defaultFn` (14 `crypto.randomUUID()` ids and 23 `new Date()` timestamps) SQL defaults, `gen_random_uuid()::text` and `now()`, so an insert from Go gets the same kind of value as one from Drizzle. Drizzle keeps its `$defaultFn` and prefers it, so TypeScript inserts are unchanged. That also keeps them off PGX's engine, which cannot yet run a multi-row `INSERT ... VALUES (DEFAULT), (DEFAULT)` on `gen_random_uuid()`. `$onUpdate` has no SQL form without a trigger, so every Go `UPDATE` sets `updatedAt = now()` itself, and so does every `INSERT` into a table whose `updatedAt` has no default (`buzz_mentorship_enrollment`, `buzz_kin_group`): Drizzle also runs `$onUpdate` when it inserts, so a TypeScript row never has a null `updatedAt` there.

## The Discord bot library

`internal/bot` is the request path of the Discord bot, ported from `sites/discord-bot/src`. The library packages below only serve a request through `internal/bot/endpoint`, which the TypeScript front reaches for the commands it lists (next section); with that list empty, no request reaches them and the TypeScript bot answers Discord alone. The TypeScript tests are the spec. Each Go test file opens with a `// ports:` line naming the file it ports, and its cases keep the TypeScript titles.

| Package | Ports | What it holds |
| --- | --- | --- |
| `internal/bot/lib` | `src/lib` | Settings read lazily from the environment, with a `ConfigError` that never holds a value. Dates in a guild's time zone, with `time/tzdata` embedded. `COMMAND_POLICY` and `Authorize`, deny by default. `IsSnowflake`, `Field`, the bounded body read, and `ParsePermissions`, which gives a `*big.Int` because the bits pass 2^53 and the text allows more than 64 |
| `internal/bot/discord` | `verify.ts`, `interactions.ts`, `outbound.ts`, `channel-permissions.ts` | The Ed25519 check on the raw body (header shape, 5 minute skew, 64 KB limit), the strict parsers over decoded JSON, the wire constants from discord-api-types, and the builders of every body the bot sends, with the exact `allowed_mentions` and flags |
| `internal/bot/discord/safetext` | `safe-text.ts` | The render boundary: `SafeText` and `PlainText` that only this package builds, escaping, truncation and chunking of untrusted text, mentions and timestamps |
| `internal/bot/discord/client` | `client.ts` | The one REST client. Every send passes the managed channel check first, and a thread is judged by the parent Discord reports |
| `internal/bot/handlers` | `src/handlers`: `router.ts`, `ping.ts`, `setup.ts`, `config.ts`, `mytasks.ts`, `club-roles.ts`, `render.ts`, `dependencies.ts` | The router and the four commands moved so far, see "The bot's endpoint" |
| `internal/bot/endpoint` | `src/http/interactions.ts` | The two internal routes, see "The bot's endpoint" |
| `internal/bot/testsupport` | `test/support` | Fixtures shared by the bot's tests: placeholder IDs, a signer standing in for Discord, the hostile text list |

**One way out.** golangci-lint's `forbidigo` refuses `http.Client`, `http.Get`, `http.NewRequest` and the client methods `Do`, `Post` and `Head` anywhere under `internal/bot` except `internal/bot/discord/client` and test files. It replaces the TypeScript rule that bans `fetch` outside `client.ts`. The patterns are source text, so they read `http.`; `pkg: ^net/http$` keeps a header's `Get` out of it.

**Bodies.** `Body[K]` takes its kind from a type parameter, but `SerializeDirectResponse` and `IsEphemeralInitialResponse` read the JSON, never the kind, so a body converted to another kind is still judged by what it would post.

**Text.** Go strings are UTF-8 and the TypeScript bot's are UTF-16. Lengths are counted in UTF-16 units (`TextLength`), and an invalid byte stands in for a lone surrogate and is removed with them. The standard library has no grapheme segmentation, no Emoji, Extended_Pictographic or Default_Ignorable property and no normalization, so `safetext` carries its own. `unicode_tables.go` is generated by `go generate ./internal/bot/discord/safetext` from the Unicode Character Database for the Go toolchain's `unicode.Version` (17.0.0, the same as Bun's ICU), and a test fails when a Go upgrade moves that version. Normalization is `golang.org/x/text/unicode/norm`, already in `go.sum` through protovalidate and now a direct dependency. `testdata/golden.json` holds what the real TypeScript returns for a corpus of hostile and awkward text, written by `bun testdata/gen-golden.ts` in that folder, and `TestGolden` requires byte-identical output.

**Known differences from the TypeScript.** `encoding/json` turns a lone surrogate escape into U+FFFD, which stays visible, where the TypeScript drops it; Discord does not send them. Numbers that must be whole (types, positions, flags) are refused when they are not, where JavaScript keeps 1.5. `cron-auth.ts` and its 11 cases in `env.test.ts` move with the cron endpoint.

## The bot's endpoint

The bot moves to Go a command at a time, as the tRPC routers do (D5, "Strangler"). Discord still calls the TypeScript endpoint, `/api/discord/interactions`, which checks the signature, the application and the allowed servers as before. `sites/discord-bot/src/http/go-routes.ts` lists the commands and custom_id prefixes that Go answers, and `GO_ROUTES` is empty, so nothing is forwarded and the endpoint answers exactly as it did (`src/http/interactions-unchanged.test.ts` pins that). Moving a command is listing its path and its panel's prefixes in one change; moving it back is removing them. Go must answer every prefix a command's reply can carry before the command is listed.

| Route | Answer |
| --- | --- |
| `POST /internal/discord/interactions` | `{"reply": <the JSON for Discord>, "deferred": "<sealed text>"}`. `deferred` is there when the route has work after the acknowledgement |
| `POST /internal/discord/deferred` | the sealed text as the body; `204` once the work is done |

Both sit under `/internal`, outside every prefix the public rewrites send here (`/api/backend`, the cron paths and the Discord path), and answer only a caller that holds `BACKEND_INTERNAL_SECRET` (`x-buzz-internal`, checked before anything is routed or read, as for `/rpc`). P2's root `vercel.toml` must keep it so: no rewrite `source` may match `/internal`.

**Go checks again.** The front forwards the raw body and Discord's two signature headers. Go verifies the Ed25519 signature over those bytes, the five minute skew, the 64 KB limit, the application and the allowed servers itself, so a request that arrives with the secret but without a valid signature, or with an old one, is refused (`401`, `403`, `413`). Only `DISCORD_PUBLIC_KEY`, `DISCORD_APP_ID` and `ALLOWED_GUILD_IDS` are read, per request, and a missing one is a `500` that names the setting and never holds a value. Nothing of the request, its token or the sealed text is logged.

**What the front does.** `askGo` waits at most 2.5 s (Discord allows 3). When Go cannot be reached, answers anything but `200` with a reply, or answers one that could post where others can see (`isDirectPayload`, the rule the endpoint already applies to its own replies), the member gets the fixed private "try again" reply. There is no retry and no fall back to TypeScript, because Go claims an interaction only in its deferred work, so nothing has run that a retry would repeat. A `deferred` text goes to `waitUntil(relayDeferred(...))`, which posts it to `/internal/discord/deferred` and keeps the invocation alive until Go is done. The front needs `PRIVATE_API_URL` and `BACKEND_INTERNAL_SECRET`, as the facade does.

**Deferred work.** What the second request needs is the interaction, which holds the token that lets its holder reply as the bot. The first answer carries it sealed: AES-256-GCM under a key made from `BACKEND_INTERNAL_SECRET` (HMAC-SHA256 of a fixed label), over the exact signed request (signature, timestamp and body). The front passes the text back unread. The second request opens it, then runs every check of the first on what it holds, so a sealed text is good only while its signature is fresh, and it runs the route again on the longer deadline: the config read, the gate and, for a route that changes state, the claim of the interaction ID, so a replay of either request changes nothing twice. A route that is refused at that point edits the reply with the fixed refusal. Rotating the secret ends the sealed texts in flight, which live five minutes at most.

**Time limits.** The read before the acknowledgement is bounded at 2.2 s (`bot.InteractionDeadline`), which leaves time for the fixed reply. The work after it runs on the 8 s store deadline per statement, and the whole request stops at 55 s (`endpoint.DeferredDeadline`), under the function's 60.

**The router** ports `src/handlers/router.ts` and keeps its guarantees: a route is found by exact match in a map, so `constructor` and `__proto__` find nothing; every route's action is in the policy and in the family of its key; a gate can be made only by `NoRow` and `TierOnly`, and `NewRouter` refuses a copy, a gate for another action, a tier-only gate beside a reply, a gate that does not fit the row its action needs (the TypeScript types did that), and a public route that does more than reply. Authorization is `lib.Authorize` or `lib.HoldsTierFor` with an actor parsed from the interaction's own payload, deny by default. Replies are built by the `discord` package, so `allowed_mentions` is exact (`parse: []`, and only the users and roles a message names), and `SerializeDirectResponse` refuses a body that could post publicly.

**Commands moved:** `/ping`, `/setup` (and its Confirm button), `/config` (its panel and buttons) and `/mytasks`. `/config` re-adding a forum redraws the posts of its events and sends their hand-offs, which needs the overview and the step workflow of `/event`. Those come with the event commands, and until then `handlers.Posts` is `unportedPosts`, which redraws nothing, so a re-added forum's reply says its posts could not be updated. List `/config` in `GO_ROUTES` after that, or accept that reply.

**Deploying it.** The Go service reads `DISCORD_BOT_DATABASE_URL` (the `bot_app` role, never `DATABASE_URL`), `DISCORD_BOT_TOKEN`, `DISCORD_PUBLIC_KEY`, `DISCORD_APP_ID` and `ALLOWED_GUILD_IDS`, besides `BACKEND_INTERNAL_SECRET`. Without `DISCORD_BOT_DATABASE_URL` the routes still mount and only `/ping` answers.

## The bot's database layer

`internal/db/bot` ports `sites/discord-bot/src/db`: every statement the bot sends to the `discord_bot` schema, as the `bot_app` role. Nothing else may name that schema. depguard keeps other packages from importing it (only `internal/bot` and `cmd` may, and it may not import `internal/db/buzz`), and `TestOnlyThisPackageNamesTheBotSchema` fails on any other Go file that writes `discord_bot`.

- `bot.Open(ctx, url)` builds the pool from `DISCORD_BOT_DATABASE_URL`, through `db.Connect`, so it has the same limits and exec mode as buzz's. `Store` wraps it with a deadline: 8 s, or `InteractionDeadline` (2.2 s) for a handler Discord is waiting on.
- Every write goes through `transact` (`write` for a single statement, such as an interaction claim) and every read through the pool. `transact` runs the write in one transaction at the default isolation, read committed, which the task quotas need. It sets `SET LOCAL statement_timeout`, `idle_in_transaction_session_timeout` and `transaction_timeout` (Postgres 17) to the deadline, so the server cancels a slow statement, ends a transaction the caller left idle and bounds the whole of it, and its locks go. A COMMIT already sent gets up to two seconds more; a caller told `Unavailable` may still have had that one reply lost. `transact` sets `transaction_timeout` only when the server reports Postgres 17 or later; `docs/SETUP.md` requires 17 and production runs 18. The lock order is in the package comment.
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
