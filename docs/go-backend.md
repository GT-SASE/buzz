# Go backend

`sites/backend` is the Go service behind the website. It handles everything a member or officer does in the portal, runs the scheduled jobs and the Discord bot, and owns the database schema. The Next.js app in `sites/web` draws the pages and calls this service.

New here? Read [developer-guide.md](developer-guide.md) first, then the first four sections below. The rest is reference: look things up when you change that part.

## Contents

**Start here**

- [How a call travels](#how-a-call-travels)
- [Routes](#routes)
- [Run it](#run-it)
- [Add or change something](#add-or-change-something)

**Rules you can break by accident**

- [Security rules](#security-rules)
- [Limits](#limits)
- [Lock order](#lock-order)

**The parts**

- [Services](#services)
- [How the web app calls Go](#how-the-web-app-calls-go)
- [The anonymous mount](#the-anonymous-mount)
- [Uploads and stored images](#uploads-and-stored-images)
- [Events and check-in](#events-and-check-in)
- [Elections](#elections)
- [The outbox](#the-outbox)
- [Email and Discord posts](#email-and-discord-posts)
- [Members and the board](#members-and-the-board)
- [Scheduled jobs](#scheduled-jobs)
- [The bot's endpoint](#the-bots-endpoint)
- [The bot's reminders](#the-bots-reminders)
- [The bot's code and database](#the-bots-code-and-database)

**Database and deploys**

- [The database layer](#the-database-layer)
- [Settings](#settings)
- [Deploying](#deploying)
- [Rolling back](#rolling-back)
- [Reproducible build](#reproducible-build)
- [The MCP server](#the-mcp-server)

## How a call travels

A portal page asks for data like this:

1. The browser sends `POST /api/rpc/buzz.v1.<Service>/<Method>` to the Next app.
2. The Next proxy checks that the browser may name that method. It then calls Go at a private address and adds two headers: a shared secret and the member's session.
3. Go checks the secret, before it looks at the path or the body.
4. Go looks up the session in the database and reads the member's role.
5. Go compares the role with the method's access level.
6. Go checks the request against the validation rules in the `.proto` file.
7. The handler runs.

A server component skips step 1 and calls Go directly over the private address.

| Header | Holds | Checked in |
| --- | --- | --- |
| `x-buzz-internal` | `BACKEND_INTERNAL_SECRET` | `internal/auth/internal.go` |
| `x-buzz-session` | The value of the Auth.js session cookie | `internal/auth/session.go` |

- **Sign-in stays in Next.** Auth.js handles Google and writes the session rows. Go only reads them and never extends a session.
- **The role is read on every call.** A demotion or a revoked session takes effect on the next request.
- **A database error is an error.** Go never treats it as "not signed in".

Some addresses go straight from the browser to Go. Vercel sends them there through the rewrites in `vercel.toml`. See [Routes](#routes).

## Routes

### Public routes

The rewrites in `vercel.toml` send these to Go.

| Route | What it does | Who may call it |
| --- | --- | --- |
| `GET /api/backend/version` | The version and the commit that is running | Anyone |
| `POST /api/public/buzz.v1.PublicService/<Method>` | [The anonymous mount](#the-anonymous-mount) | Anyone |
| `GET /events.ics` | The calendar feed | Anyone |
| `GET /events/:id/calendar.ics` | One event as a calendar file | Anyone |
| `GET /board/photo/:id` | A photo of someone on the current board | Anyone |
| `GET /page-image/:id` | An image from a page officers wrote | Anyone |
| `GET`, `POST /api/portal/resume` | A member's own resume | The member |
| `GET /api/portal/admin/members/:id/resume` | A member's resume | Officers |
| `POST`, `DELETE /api/portal/headshot` | A board member's own photo | The member |
| `POST /api/admin/page-image` | Uploads an image for a page | Officers |
| `GET /api/cron/elections` | [The daily elections job](#scheduled-jobs) | Vercel Cron |
| `GET /api/cron/discord-reminders` | [The bot's reminders](#the-bots-reminders) | Vercel Cron |

### Private routes

Only a caller on the private address reaches these.

| Route | What it does |
| --- | --- |
| `POST /rpc/buzz.v1.<Service>/<Method>` | Every service except `PublicService` |
| `POST /internal/discord/interactions`, `POST /internal/discord/deferred` | [The bot's endpoint](#the-bots-endpoint) |
| `POST /internal/election/announcements/drain` | Sends election announcements that are owed. See [The outbox](#the-outbox) |
| `GET /healthz` | Answers `ok` |
| `GET /healthz/db` | Checks the database, and reuses the answer for 15 seconds |

### How paths are matched

- Go matches a path exactly as it was sent. It never cleans or redirects one.
- A path with `.`, `..`, an empty segment or an encoded slash is a 404. Otherwise `/rpc/../api/backend/version` would reach the `/rpc` handler.
- A trailing slash is a 404. A wrong HTTP method on a known path is a 405.

The code is `newEngine` and `plainPath` in `cmd/server/main.go`.

## Run it

To run the whole portal on your computer, follow [the developer guide](developer-guide.md#run-the-portal-on-your-computer). The service listens on `$PORT`, or 3001 when it is unset. It does not read `.env` itself.

These scripts are in `sites/backend/package.json`. Run them with `bun run --cwd sites/backend <script>`.

| Script | What it does |
| --- | --- |
| `dev` | Starts the server |
| `db:migrate` | Applies the site's migrations to `DATABASE_URL`. Disposable databases only |
| `typecheck` | `go vet` and `go build` |
| `lint` | golangci-lint |
| `test` | The tests that need no database |
| `test:db` | Every test. The database tests skip when `TEST_DATABASE_URL` is unset |
| `mcp` | [The MCP server](#the-mcp-server) |

- **Go version.** It comes from the `toolchain` line in `sites/backend/go.mod`. Any Go from 1.21 on downloads that version by itself.
- **Tools.** golangci-lint, govulncheck and sqlc are pinned in `sites/backend/tools/go.mod`, a separate module, so the service does not depend on them. Run one with `go tool -modfile=tools/go.mod <name>`. The first build of golangci-lint takes a few minutes.
- **Race tests need cgo.** On Windows, `go test -race` needs `CC` to point at a 64-bit gcc.

### Tests

Use a Postgres **server** you can throw away, not only a throwaway database. The Go tests create roles, and roles belong to the whole server. The steps are in [Running the tests](../README.md#running-the-tests).

- `internal/testdb` gives each test its own database, built from the migrations. It refuses an address that is not on your computer.
- `internal/rpc/rpctest` calls a service through the real access check and validation, as a member with the role you choose.
- Build a service on a nil pool to prove that a refused call never reaches the database.
- No test reaches a mail server or Discord. Those clients are fakes.
- A test that uses only a package's exported names goes in `sites/backend/tests/<area>`. One that needs private names stays beside its code.

A comment such as `// ports: ...` names a file from the old TypeScript backend, which is deleted. You can ignore it.

## Add or change something

[AGENTS.md](../AGENTS.md#how-to) has the steps for adding a method, a table and an officer page. This section explains the parts of those steps that people get wrong.

### The contract

`packages/contract/proto/buzz/v1` holds the `.proto` files. They define every service, method and message. After an edit, run:

```
bun run --cwd packages/contract generate
```

This writes Go to `sites/backend/internal/gen` and TypeScript to `packages/contract/src/gen`. Commit both. CI generates them again and fails if they differ.

Rules for a new method:

- **Set the access option.** It is one of `ACCESS_MEMBER`, `ACCESS_OFFICER`, `ACCESS_SUPER_ADMIN` or `ACCESS_PUBLIC`. The server does not start if a method has none.
- **Update `access.golden`.** Run `go test ./internal/rpc -update` in `sites/backend` and read the diff. A lowered level is a security change.
- **Put the service's name in the message name**, such as `ResumeServiceMineRequest`. All messages share one package, so two services with a `Mine` method would collide.
- **Never put `user_id` in a member's request.** See [Security rules](#security-rules).
- **Use `optional bool` with `required`** when the caller must send true or false. A plain `bool` cannot tell false from missing.
- **Use a `string` with an `in` rule for names such as `member.set_role`.** Enum names must be upper case. A new audit action goes in `audit.proto` and in the web's list, and `tests/contract/audit-enums.test.ts` compares the two.

### Handlers

- **Errors.** Use `rpc.Refuse(code, message)` for a sentence the member should read, and `rpc.Invalid` for a problem with one field. Any other error shows a general message, and the real cause goes only to the log.
- **Text.** Validation rules in the `.proto` file cannot trim text or compare two fields. Do that in the handler.
- **Length.** Count characters with `jstext.ZodLen`, so an emoji counts as one. The page slug is the exception: it uses `jstext.UTF16Len`, because the web counts it that way.
- **Time.** Take the clock as a field or an argument, so a test can move it. Read it once per call. Cut stored times to whole milliseconds (`internal/jstime`), because the web cannot hold anything finer.
- **Audit log.** Write the audit row with `audit.Record`, in the same transaction as the change. An export or a download writes its row before it returns the data, so one that cannot be logged is not served.
- **Email and posts.** Send them after the transaction commits, never inside it. A slow mail server would otherwise hold the locks, and a rolled-back change would already be announced.

### SQL

- Fixed queries go in `db/queries/buzz`. Run sqlc after a change: `CGO_ENABLED=0 go tool -modfile=tools/go.mod sqlc generate`. CI fails if the output is out of date.
- A query with optional filters is written by hand, as in `internal/rpc/audit`. A value from a request is only ever a `$1` parameter, never part of the text.
- An `UPDATE` must set `"updatedAt"` itself, because the database has no trigger for it. `db/queries/queries_test.go` checks this and lists the exceptions.

## Security rules

Each of these is a rule someone could break with a small edit.

### What must stay private

- **No rewrite in `vercel.toml` may send `/rpc` or `/internal` to the backend.** Those routes trust the caller to be the Next app. `tests/repo/deploy.test.ts` fails if a rewrite does.
- **`PRIVATE_API_URL` comes from Vercel.** Never set it to a public address. The session and the secret travel in the headers of every call.
- **Never follow a redirect on a call to Go.** The secret would go to the new address.
- **`BACKEND_INTERNAL_SECRET`, `CRON_SECRET` and `AUTH_SECRET` need at least 32 characters.** Go treats a shorter one as missing and refuses the calls that depend on it.

### Who is calling

- **Take the member from `rpc.CallerFrom`, and from nowhere else.** If a request could name the member it acts for, one member could act as another. `TestMemberRequestsCarryNoUserID` checks it.
- **Register a service only through `Mux.Register`, and pass on the options it gives you.** They hold the access check. `TestRPCRefusesAnonymousCallers` calls every method without a session and expects a refusal.
- **Request compression stays off.** A small compressed body can expand to gigabytes, and Go would unpack it before any check runs.
- **Never log a session, a secret or a connection string.** Log the name of the setting instead.

### What must never be returned

- **The check-in code.** Anyone who has it can check in. Only `PresentCode`, for officers, returns it. Tests fail if another response has a field for it.
- **Who voted for whom.** See [Elections](#elections).
- **Private fields in `PublicService`.** Its answers go to the whole internet. `TestNoMessageOfPublicServiceHasAFieldForAPrivateValue` holds the messages to a list of field names. Read that test before you add a field.
- **The cause of an unexpected error.** It can name the database host or hold someone's email.

## Limits

### Time

These limits depend on each other. Changing one can break another.

| Limit | Value | Where |
| --- | --- | --- |
| The web waits for a call to Go | 15 s | `sites/web/src/rpc/shared.ts` |
| Next routes that call Go may run | 60 s | `maxDuration` in each route |
| The backend may run | Vercel's default, 300 s on the Hobby plan. Never set it below 60 s | Checked in `tests/repo/deploy.test.ts` |
| A scheduled job or an announcement drain | 55 s | `internal/cron`, `cmd/server/drain.go` |
| The server writes an answer | 60 s | `run` in `cmd/server/main.go` |
| The server reads a request | 15 s, or 45 s for an upload | `cmd/server/main.go`, `cmd/server/resume.go` |
| One database statement | 10 s | `internal/db`, or the database role. See [The database layer](#the-database-layer) |
| Shutdown waits for running requests | 10 s | `cmd/server/main.go` |

### Size

| Limit | Value |
| --- | --- |
| A request to `/rpc` | 5 MB. Vercel refuses a body over 4.5 MB first |
| A request through the browser proxy | 1 MB |
| A request to `/api/public` | 4 KB |
| An uploaded image | 5 MB and 40 megapixels |
| A resume | 2 MB |

### Database connections

Each running copy of the service opens at most **five** connections. The anonymous routes can use at most four of them, so one is always left for the portal. The numbers are in `internal/rpc/public/memo.go`, with the reasons. Read them before you add a public route that reads the database.

### Rate limits

`internal/ratelimit` counts calls per member in the table `buzz_rate_limit`, so all copies of the service share the count. The numbers are in `ratelimit.go`, and a test pins them.

- Pass the limiter the pool, never a transaction. A refused call must stay counted when the work rolls back.
- No limit may use a window longer than an hour, because older rows are deleted.
- `/api/public` has no rate limit in the code. Put one in the Vercel firewall if it is abused.

## Lock order

Two calls that lock the same rows in a different order can block each other. Postgres then ends one with a deadlock error (`40P01`). Keep these orders when you write a new query.

| Area | Order | Test |
| --- | --- | --- |
| SASE KIN | The group, then the member's sign-up, then their seat. Several sign-ups: by member id | `TestLockOrder` |
| Events | The event first, then the rows that belong to it. Several events: by start time | `internal/rpc/event/lockorder_test.go` |
| Elections | The election first. `FOR UPDATE` to change its phase or add or remove a position, `FOR SHARE` for any other write that depends on the phase | `internal/rpc/election/officer_rules_test.go` |
| Roles | The two member rows, by id | `internal/rpc/member/admin_test.go` |
| The bot | See the comment at the top of `internal/db/bot/store.go` | `internal/db/bot/concurrency_test.go` |

One exception is on purpose. Checking in to an event **without** a seat limit takes a shared lock, so a crowd at the door does not queue. The cost is that an officer who edits the event during a rush waits for the rush to pass.

## Services

Each service is a package in `internal/rpc`, mounted in `cmd/server/rpc.go`. The exact list of methods and access levels is `internal/rpc/access.golden`.

| Service | What it covers |
| --- | --- |
| `AnnouncementService` | The banner on the public site |
| `AuditService` | The audit log and the points ledger |
| `AuthService` | Who the caller is |
| `ChapterService` | Chapter statistics for officers |
| `CommitteeService` | Recruiting cycles and applications |
| `ElectionService` | [Elections](#elections) |
| `EventService` | [Events, RSVPs and check-in](#events-and-check-in) |
| `HeadshotService` | Board photos |
| `MemberService` | [The roster, roles, profiles and the leaderboard](#members-and-the-board) |
| `MentorshipService` | SASE KIN: sign-ups, groups and KIN points |
| `NotificationService` | Which emails a member has switched off |
| `PageService` | Pages officers write |
| `PublicService` | What an anonymous visitor may read |
| `ResumeService` | Resumes |
| `SiteContentService` | The FAQ, sponsors, social links, program text and trip photos |

A few behaviours are not obvious from the method names:

- **KIN points.** Giving points is not safe to repeat: two calls give them twice.
- **Banner links.** A link must be a path on this site or an `https` address. `//host` is refused, because a browser reads it as another site.
- **Site content.** Every save adds a row, and the highest version is live. A save names the version it started from, and is refused if someone else saved since. A section with no row shows the text in the web app's code.
- **Pages.** [AGENTS.md](../AGENTS.md#how-the-page-builder-stores-pages) explains how drafts, versions and redirects are stored. Go keeps its own copy of the reserved page addresses, and tests compare it with the web's.
- **Terms.** Semesters and school years are in `internal/terms`. The web has its own copy in `sites/web/src/lib/terms.ts`. Change both.

## How the web app calls Go

The code is in `sites/web/src/rpc`. AGENTS.md lists [what each file does](../AGENTS.md#calling-go-from-the-web-app-siteswebsrcrpc).

A page runs a query on the server, and a client component reads it:

```tsx
await prefetch(AuditService.method.log, {});
return <HydrateClient><AuditTable /></HydrateClient>;
// in AuditTable: const { data } = useQuery(AuditService.method.log, {});
```

- `prefetch` swallows a failure, and the browser then asks again. Await it inside the page's Suspense body, or the server and browser HTML can differ.
- `load` waits and fails loudly. Use it when the page itself needs the answer.
- If `PRIVATE_API_URL` or `BACKEND_INTERNAL_SECRET` is missing, every call fails.

### The browser proxy

`proxy.ts` is the browser's only way to `/rpc`. What it does:

- **It forwards only listed methods.** `services.ts` holds `ALLOWED`. A new service is added there by hand, and a test fails until it is.
- **It never forwards the methods in `ROUTE_ONLY`.** They store files without the checks that the upload routes make first.
- **It builds the headers itself.** Nothing from the browser reaches Go except the body and the session, so a browser cannot send its own secret.
- **It returns only the status and the JSON.** Go's own headers stay private.
- **It does not decide who may call a method.** Go does.

If the proxy answers 503, the cause is one of these: Go cannot be reached, Go sent something that is not JSON, a setting is missing, or the two services hold different secrets. A 504 is a timeout.

### Public pages

Public pages do not call Go. The loaders in `sites/web/src/data` read the tables with plain SQL through the web app's own connection pool. If you rename or drop a column, check those loaders too. `tests/web/public-loaders.integration.test.ts` runs each one on a migrated database.

## The anonymous mount

`PublicService` answers the reads a public page needs without a session: the banner, pages, the calendar, one event, recruiting and the board. The web app does not call it yet, but it is live and anyone can.

It is kept apart from the other services:

- It is mounted only at `/api/public`, and nothing else is mounted there.
- It runs only `ACCESS_PUBLIC` methods. `/rpc` refuses to register one of those.
- It ignores cookies and secrets, so a handler there has no caller.

Anyone can call it as often as they like, so it protects the database:

- An answer is kept for 10 seconds and shared between callers. An officer's change can therefore show up to 10 seconds late.
- Only a few reads run at once. When too many wait, the rest are refused with "Too many requests. Try again shortly."
- An error is never kept, and a database error is never turned into an empty answer.
- The caller's own timeout is ignored. Otherwise a caller could make a shared read fail for everyone.

The image routes and the event calendar file share the same budget. When it is used up they answer 503 with `Retry-After: 1`.

## Uploads and stored images

The browser sends these files straight to Go. The routes are in `cmd/server/resume.go`, `cmd/server/uploads.go` and `cmd/server/images.go`.

### Checks, in order

The shared checks are in `cmd/server/portal.go`:

1. Security headers go on the answer, and it is never cached.
2. The request must come from this site. This covers every upload and delete, and an officer's download, because that one writes an audit row.
3. Go reads the session cookie itself. `TestSessionCookieNamesMatchTheWebs` fails if the cookie's name changes on one side only.
4. Officer routes check the role.
5. A body that is too large is refused before it is read.

For an image, the member's rate limit is counted before the file is read. A bad file therefore still uses up an attempt, and nobody can make the server decode images without limit.

### Images are always made again

`internal/imageproc` decodes the upload and writes a new file. This removes metadata such as the location, and stops a file that only claims to be an image. Never store the uploaded bytes.

| Kind | Result |
| --- | --- |
| Board photo | JPEG, 400 by 400, at most 200 KB |
| Page image | JPEG, or PNG if it has real transparency. At most 1600 wide, 10,000 tall and 1 MB |

Images stored before Go did this work are WebP. The public routes serve whichever type is stored.

### Serving them

- `/page-image/:id` serves any stored page image.
- `/board/photo/:id` serves a photo only while its owner holds a board seat.
- Both let browsers cache the image for a year, because a changed photo gets a new address. A missing image is cached for one minute, and a failed read is never cached.
- After a photo upload, the settings page calls the `refreshBoard` server action. Go cannot clear the web app's cache itself.

### Resumes

Resumes are stored in the database as base64 text. An officer's download writes a `resume.download` audit row before it returns the file.

## Events and check-in

### The check-in code

Each event has a stored key. The code on the slide is that key plus a signature made from `AUTH_SECRET` (`internal/checkincode`).

- The code stays the same until an officer makes a new one. The old one stops working at once.
- Changing `AUTH_SECRET` changes every code.
- Without a usable `AUTH_SECRET`, check-in stops working. It never falls back to an unsigned code.

### Checking in

- A member can check in from two hours before the start until a day after it.
- Go looks the event up first, then locks it and checks everything again, because an officer may have closed it in between.
- The unique key in the database decides a double tap, not an earlier read.
- The points the event is worth at that moment are saved with the check-in. A row in the points ledger is written in the same transaction.
- An officer can add someone by hand, past the seat limit. Removing a check-in writes a second ledger row that cancels the first.

### RSVPs and the waitlist

- When an event is full, a member joins a waitlist. A freed seat goes to the first person in line, in the same transaction.
- Every action that can free a seat also moves the line up: a cancel, an edit, a restore and a new RSVP.
- Nobody is moved onto a seat of an event that has started or is archived.
- Lowering the seat limit removes nobody.
- Waitlist times are stored in whole milliseconds. A finer time would show a member one place too low.

### Recurring events

A series is a set of ordinary event rows, made together. "The same time each week" means the same time on the clock in Atlanta, so an 8 pm meeting stays at 8 pm when the clocks change. An edit applies to one event or to it and every later one.

### Feedback

- A member can send or change it only for an event they checked in to that is not archived, from its start until 14 days after. `feedbackRefusal` in `internal/rpc/event/feedback.go` is the rule.
- Officers get the count, and from the third answer the average, the count of each rating and the comments. No response says who wrote what or when, comments are in alphabetical order, and saving writes no audit row.
- Removing an account deletes its answers. Removing a check-in does not, or the change in the totals would show which answer was theirs.

### The calendar feed

- `/events.ics` is the feed people subscribe to. Vercel's cache keeps it for an hour.
- If the database cannot be read, it answers 503. It never sends an empty calendar, because subscribers would see every event cancelled.
- `/events/:id/calendar.ics` is what the "Add to calendar" links open. It is not the emailed invite, so someone who uses both sees the event twice.

## Elections

An election moves through nominating, voting, closed and published. [README.md](../README.md#elections) describes what members and officers see.

### Changing the phase

`internal/election` is the only code that changes a phase. An officer's button, the daily job and a member's visit all go through `Flow.Advance` or `Flow.RunScheduledFlips`.

- A scheduled change happens on the first visit to the elections pages after its time. The daily job at 09:00 UTC catches the rest.
- A nomination, a vote or a position edit either lands before the change or sees the new phase. The locks in [Lock order](#lock-order) guarantee that.
- After the closing time, a vote is refused even if nothing has changed the phase yet.

### Ballot secrecy

**Nobody may be able to work out who voted for whom, not even someone who can read the database.** Two tables make that possible:

- `buzz_election_voter` says who voted.
- `buzz_election_ballot` says what was chosen. It holds no member and no time.

The rules:

- Never add a value that links a row in one table to a row in the other, such as a time or a shared id. The position is the only thing both hold.
- Never write a query that names both tables, not even for an export.
- Never log a vote or write an audit row for one.
- Closing an election rewrites its ballots in random order with new ids. Do not remove that step: without it, the order of the rows would match the order of the voters.

The tests are `TestNoQueryJoinsVoterToBallot`, `TestAVoteWritesVoterAndBallotWithNoValueInCommon`, `TestBallotsStoreWhatWasChosenWithNoVoter`, `TestVotingLeavesNoTraceInTheLogOrTheAudit` and `TestBallotShuffleAtClose`.

### Positions with several winners

`seats` on `buzz_election_position` says how many people win, up to 10. Voters rank that many candidates. With 3 seats, a first choice is worth 3 points, a second 2 and a third 1. The counting is in `internal/election/count.go`.

The database refuses a ballot without points on such a position. That matters for a rollback: see [Rolling back](#rolling-back).

## The outbox

When an election opens nominations, opens voting or publishes results, the chapter emails its members and posts in Discord. That can take longer than one request may last, so the announcement is saved first and sent afterwards.

1. The phase change writes a row in `buzz_election_announcement`, in its own transaction. If the change fails, there is no announcement.
2. A **drain** claims the row, emails five members at a time and saves its place after each batch.
3. When everyone has been told, the row is marked as sent.

Closing the polls and reopening nominations are not announced.

### What starts a drain

- **An officer's click.** It sends for up to 5 seconds in the same call. The officer sees how many went out, and whether some are left.
- **A visit to an elections page, or a vote, that changed the phase.** Go adds the header `x-buzz-drain` to its answer. The web app then calls `/internal/election/announcements/drain`, after it has answered the visitor.
- **The daily job at 09:00 UTC.** It finishes whatever the others left.

### What it guarantees

- Two drains never work on one row. A claim lasts two minutes and is renewed after each batch.
- If a drain dies, the next one continues from the saved place. At most one batch is emailed twice.
- The Discord post is claimed before it is sent, so it is never posted twice. If the drain dies during the post, the result stays `pending`.
- If the election has moved on, the old announcement is closed unsent, because it is no longer true.

Only Go reads or writes this table. The code is `internal/election/outbox.go`, and the tests are in `tests/election/outbox_test.go`.

## Email and Discord posts

`internal/mail` sends email. `internal/notify` decides what to send and to whom. A failed send is counted and logged, and it never undoes the change it belongs to.

| Message | Sent when |
| --- | --- |
| Calendar invite or cancellation | A member RSVPs or cancels, or an officer moves, archives or restores an event |
| "A seat opened" | A member moves off a waitlist. They get this even with event emails switched off, because the seat is already theirs |
| Committee decision | An officer decides on an application |
| Election announcement | See [The outbox](#the-outbox) |
| Post in the Discord channel | An event moves, is archived or is restored, or an election is announced |

### Which mail account

- **Resend** is used when both `RESEND_API_KEY` and `MAIL_FROM` are set.
- **Gmail** is used otherwise, with `GMAIL_USER` and `GMAIL_APP_PASSWORD`.
- With neither, nothing is sent, and RSVPs still work.

`MAIL_FROM` must be one plain address on a domain verified in Resend. If it is not, the key is ignored and the log says so at startup.

### Switching to Resend

The admin of a Google organisation can turn off the kind of sign-in Gmail needs here. Resend avoids that.

1. In Resend, add a domain the chapter controls. A `vercel.app` address cannot be verified.
2. Add the DNS records Resend lists, and wait until it shows the domain as verified.
3. Send a test invite and a test cancellation to a Gmail and an Outlook inbox. Check that they arrive as invites, not as attachments.
4. Set `RESEND_API_KEY` and `MAIL_FROM` in Vercel and redeploy.

Switch when few upcoming events have RSVPs. Invites already sent name the Gmail address as the organizer, and some calendars ignore an update from a different one. To go back, remove either variable and redeploy.

### Sending limits

| Account | Limit |
| --- | --- |
| Resend, Free plan | 100 emails a day, 3,000 a month, counted per recipient |
| Resend, any plan | 10 requests a second for the whole team. One copy of the service stays under 8 |
| Gmail | About 500 a day, or 2,000 on Workspace |

These are the limits as last checked. Look at the provider's site before you rely on them. An election announcement to every member can pass the Free plan's daily limit. A refused email is not tried again later.

**A member can cause at most 8 calendar emails an hour:** 4 for their own RSVPs and cancels, and 4 for seats that opened for them. Without a limit, one account that RSVPs and cancels in a loop could use up the day's quota for everyone. The two counts are separate, so a member's own clicks can never silence the news that a seat is theirs.

When the count is used up, the RSVP still works and only the email is skipped. The log says `invite email withheld`. If you see that often, many accounts may be doing it together: lower the numbers in `internal/ratelimit`, or move to a paid Resend plan.

### How long a send may take

- A member's own invite gets 8 seconds, so the answer arrives before the web app gives up at 15.
- Everything else gets up to 45 seconds, even if the browser has gone. A member who is not told keeps the wrong time in their calendar, and nothing sends it again.
- Five emails are sent at a time.

## Members and the board

### Roles

- Only a super admin changes roles, and nobody can change their own. So there is always at least one super admin.
- `SetRole` reads the caller's role again inside its transaction. Two super admins who demote each other at the same moment cannot both succeed.
- Winning an election never changes a role. `Handover` only lists who won and who has access.

### Removing an account

Removing an account keeps the row in `buzz_user` but takes the person out of it, so check-ins, points and election records still add up. The name becomes "Former member" and the email ends in `@removed.invalid`. Everything personal is deleted.

**That email ending is what marks a removed account.** Two rules follow:

- A new query that lists or emails members must leave those rows out, as `member.sql` and `election.sql` do.
- A new table that holds something personal must be cleared in `db/queries/buzz/removal.sql`.

Officers must be demoted before they can be removed. An approved candidate cannot be removed while an election of this school year is voting. The daily elections job clears anything that was written to a removed account afterwards.

### Who is on the board

The board page, the officer handover page, the photo upload and the photo route all follow one rule. It is written twice: `internal/rpc/headshot/board.go` and `sites/web/src/data/board-seats.ts`. **Change both together.** The full rule is in the comment above `boardFromResults`. In short:

- It starts from the last full election and applies each later one, so a special election replaces only its own positions.
- If a winner's account was removed, the seat stays open. The runner-up does not get it.

## Scheduled jobs

Vercel calls both jobs with `Authorization: Bearer $CRON_SECRET`. The schedules are in `vercel.toml`.

| Job | Time (UTC) | What it does |
| --- | --- | --- |
| `/api/cron/elections` | 09:00 | Changes election phases that are due, sends owed announcements, and cleans up removed accounts |
| `/api/cron/discord-reminders` | 15:00 and 17:00 | [The bot's reminders](#the-bots-reminders). The second run only recovers a failed first one |

- These addresses are public, so the secret is the only protection. Headers such as `x-vercel-cron-*` prove nothing, because anyone can send them.
- **If `CRON_SECRET` is missing or shorter than 32 characters, both jobs answer 401 and nothing runs.** Look for `CRON_SECRET is unset or too short` in the log at startup.
- A job that has started finishes even if the caller hangs up.
- On the Hobby plan, a job can start at any point within its hour.

## The bot's endpoint

Discord calls `/api/discord/interactions`, which is a Next route. It is a **relay**: it checks the request and passes it to Go over the private address. The code is `sites/web/src/server/discord-relay.ts` and `internal/bot/endpoint`. For what the bot does, read [discord-bot/README.md](discord-bot/README.md).

### What happens to one command

1. The relay checks Discord's signature. It answers Discord's ping itself.
2. It sends the untouched body and the signature to `/internal/discord/interactions`.
3. Go checks the signature again, and that the app and the server are allowed.
4. Go answers `{"reply": ..., "deferred": ...}`. The reply goes to Discord. `deferred` is there only when more work is needed.
5. After the reply, the relay sends `deferred` back to `/internal/discord/deferred`, and Go does the work.

There are two steps because Discord waits only 3 seconds. The relay waits 2.5 seconds for Go. If Go is slower, or its reply could be seen by others, the member gets a private "try again" message.

### Rules

- **Nothing may read the body before the relay does.** The signature covers the exact bytes.
- **The deferred text is sealed.** It holds a token that can reply as the bot, so Go encrypts it with a key made from `BACKEND_INTERNAL_SECRET`. The relay cannot read it. It is good for five minutes.
- **Deferred work goes through every check again.** An interaction is claimed once in the database, so sending it twice changes nothing twice.
- **Access is refused unless a rule allows it.** Every action needs an entry in `CommandPolicy` (`internal/bot/lib/permissions.go`), and the router does not build without one.

### Why it is not a rewrite

Sending Discord straight to Go needs two things nobody has tested on Vercel. `tests/repo/deploy.test.ts` keeps the relay in place until they are.

- **A5:** a Go handler can keep working after it has sent its reply.
- **A12:** a cold start of Go plus a sleeping database fits in Discord's 3 seconds.

### When the bot is off

A problem with the bot's settings never stops the rest of the service.

- Without `DISCORD_BOT_DATABASE_URL`, only `/ping` works.
- With a value that cannot be read, the bot's routes answer 503, and the log names the setting.

### Changing a command

After you change a command, run this in `sites/backend` to update the list of routes:

```
go test ./internal/bot/handlers -run TestRoutesGolden -update
```

If its options changed, also edit `cmd/buzzctl/testdata/commands.golden.json`. Then register the commands with Discord:

```
go run ./cmd/buzzctl discord register <guild-id>
```

This **replaces** the server's whole command list. Add `--print` to see what it would send. It works only for servers in `ALLOWED_GUILD_IDS`.

## The bot's reminders

`GET /api/cron/discord-reminders` runs `internal/bot/reminders`. One run sends the task and event reminders, checks the bot's health and deletes old interaction claims. It answers only `ok` or `internal error`. The details are in the log and in the table `job_runs`. [RUNBOOK.md](discord-bot/RUNBOOK.md) has the queries and what to do when a run fails.

- **The first schedule and the code must agree.** `SlotStartHourUTC` is 15, the hour of the first run in `vercel.toml`. If you move one, move the other. `TestBotCronDeploymentSettings` checks it.
- **A reminder is claimed before it is sent**, so two runs do not send it twice. A claim left by a run that died can be taken over after two minutes.
- **A server's time zone is saved as it was typed.** If it cannot be found, only that server's reminders fail.

## The bot's code and database

| Package | What it holds |
| --- | --- |
| `internal/bot/lib` | Settings, permissions and dates |
| `internal/bot/discord` | Signature checks and the messages the bot sends |
| `internal/bot/discord/safetext` | Makes text from members safe to post |
| `internal/bot/discord/client` | The only code that sends to Discord |
| `internal/bot/handlers` | The router and the commands |
| `internal/bot/events` | An event's checklist and overview text |
| `internal/bot/endpoint` | The two internal routes |
| `internal/bot/reminders` | The daily run |
| `internal/db/bot` | Every database statement of the bot |

The linter holds these borders:

- **Send to Discord only through `internal/bot/discord/client`.** It checks that the bot is allowed to post in that channel.
- **Put a member's text through `safetext`.** Otherwise a task name could ping the whole server.
- **Only `internal/db/bot` may name the schema `discord_bot`.** The bot signs in as `bot_app`, which cannot read the site's tables.

Inside `internal/db/bot`:

- Every write goes through `transact` or `write`, which set a time limit in the database too.
- The database has no triggers. `updateRecorded` keeps the old row in `row_versions` and refuses changes that are not allowed, such as reopening a closed event. Use it for every update of a tracked table.
- Keep the default isolation level. The limits on how many tasks an officer may create depend on it.
- The bot needs Postgres 17 or newer.

`internal/bot/discord/safetext/unicode_tables.go` is generated. If a Go upgrade changes its Unicode version, a test fails. Run `go generate ./internal/bot/discord/safetext`.

## The database layer

Two sets of migrations are the only source of the schema. sqlc and the test databases are built from them.

| Set | Folder | Schema | Applied by |
| --- | --- | --- | --- |
| `buzz` | `db/migrations/buzz` | `public` | The production build, by itself |
| `bot` | `db/migrations/bot` | `discord_bot` | The owner, by hand, before the code that needs it |

### Writing a migration

- Add the next numbered file. **Never edit one that has been released:** production has already run it and will not run it again. [AGENTS.md](../AGENTS.md#add-a-table) has the steps.
- The old version of the site keeps running while the migration runs, and a rollback brings it back. So add things in one release and drop them in a later one, once no live code uses them.
- There are no down migrations. To undo a change, write a new migration.
- Production runs Postgres 17 and CI runs 18. Do not use SQL that only 18 has.
- For the bot, repeat the grants for each new object. Read "Deploy order" in [RUNBOOK.md](discord-bot/RUNBOOK.md) first.

### Running migrations

`go run ./cmd/buzzctl migrate up buzz` (or `bot`), from `sites/backend`:

- It uses `DATABASE_URL_UNPOOLED` if that is set, else `DATABASE_URL`. If both are set and name different databases, it refuses.
- It needs a direct connection, because its lock does not work through a connection pooler. It works out Neon's direct address from the pooled one.
- It prints the host and the database first. **Read that line** before you trust the result.
- It waits 3 seconds for a table that is in use, then stops with `55P03`. Run it again.
- Two runs at once take turns.

If it says the database was "built by Drizzle", you have a copy from before Go took over the migrations, such as an old backup. Run `migrate adopt` once, as [SETUP.md](discord-bot/SETUP.md) describes for the bot. It compares the schema and records the first migration as done, without changing any table.

### Connections

`internal/db` opens the pool.

- It uses Neon's pooled address, because a direct connection is slow to set up on a cold start.
- **Keep `QueryExecModeCacheDescribe`.** The usual mode prepares statements on the server, and Neon's pooler may send the next transaction to a different connection.
- A remote database must use TLS with a certificate that can be verified.
- A statement may run for 10 seconds. The pooler does not accept that setting from the service, so it has to be set on the database role: `ALTER ROLE <role> SET statement_timeout = '10s'`. Do it again if you create a new role.

## Settings

Set these in Vercel, in the project's environment variables. A change takes effect only after a redeploy. `.env.example` explains each one.

| Variable | If it is missing or wrong |
| --- | --- |
| `DATABASE_URL` | The production build fails |
| `BACKEND_INTERNAL_SECRET` | Every portal page fails. Both services must have the same value |
| `AUTH_SECRET` | Sign-in and check-in fail |
| `CRON_SECRET` | No scheduled job runs |
| `RESEND_API_KEY` and `MAIL_FROM`, or `GMAIL_USER` and `GMAIL_APP_PASSWORD` | No email is sent |
| `MAIL_REPLY_TO` | Emails have no reply address of their own |
| `NOTIFY_DISCORD_WEBHOOK_URL` | Nothing is posted in the channel |
| `DISCORD_APP_ID`, `DISCORD_PUBLIC_KEY`, `DISCORD_BOT_TOKEN`, `ALLOWED_GUILD_IDS`, `DISCORD_BOT_DATABASE_URL` | The bot does not work |
| `SITE_URL` | Optional. Without it, links use the production domain that Vercel reports |

- Of the bot's settings, the web app needs only `DISCORD_PUBLIC_KEY`. Go needs all of them.
- `DISCORD_BOT_DATABASE_URL` is the `bot_app` role, never the same value as `DATABASE_URL`.
- On Vercel, the service does not start if it cannot work out the site's address. Links in emails would point at `localhost`.
- Vercel's docs suggest that both services see all of the project's variables. We have not confirmed that a variable can be limited to one service.

To replace a secret that leaked, follow [Handling secrets](../.github/SECURITY.md#handling-secrets).

## Deploying

A merge into `main` deploys both services. [The developer guide](developer-guide.md#release-to-the-live-site) has the release steps. This section covers the project's settings and what to check.

### Project settings

One Vercel project, `buzz`, in the team `sasegt`, on the Hobby plan. `vercel.toml` at the repo root is its only config file, and `tests/repo/deploy.test.ts` pins it.

| Setting | Value |
| --- | --- |
| Root Directory | The repo root (leave the field empty). `vercel.toml` works only from there |
| Build, install and output overrides | None. Each service sets its own in `vercel.toml` |
| Web app | `[services.frontend]`, from `sites/web/` |
| Backend | `[services.backend]`, from `sites/backend/`. Vercel builds `cmd/server` |
| Region | `cle1` |
| Branches that deploy | Only `main`. There are no previews |

- Vercel's support for several services and for Go are both betas. If a build fails for no reason you can find, check Vercel's changelog.
- The rewrites run in order, and the first match wins. The last one sends everything else to the web app. Put a new public Go route above it and add it to `tests/repo/deploy.test.ts`.
- Hobby allows 100 deployments a day.

### What the build does

**Backend:**

1. Checks the downloaded Go modules.
2. Applies the site's migrations, in production only. If one fails, or `DATABASE_URL` is missing, the build fails and the old version stays live.
3. Builds the server and prints its sha256. See [Reproducible build](#reproducible-build).

**Web app:** Vercel first runs an install of its own, with an older Bun that cannot read `bun.lock` and overwrites it. So our install command restores `bun.lock`, deletes every `node_modules` folder and installs again with the right Bun.

- To upgrade Bun, change `packageManager` in the root `package.json` and `installCommand` in `vercel.toml` together.
- That first install is not pinned to the lockfile. Keep `"trustedDependencies": []` in the root `package.json`, so it cannot run a package's install script.
- `bunVersion` stays at `1.4.x` until Vercel offers 1.5.

### Check a deploy

CI's `deploy` job does the first check for you on every push to `main`. After a change to `vercel.toml`, to the routes or to the project's settings, do them all:

1. Run `SMOKE_COMMIT=<merge sha> bun run smoke`. It loads the main pages and checks that the backend runs that commit.
2. Check that the private routes are not public. Each of these must answer with the website's 404 page:
   - `POST /rpc/buzz.v1.AuthService/Whoami`
   - `POST /internal/discord/interactions`
   - `POST /internal/election/announcements/drain`
   - `GET /healthz`

   **If one answers with JSON or "Internal secret required.", a rewrite reaches the backend. Roll back.**
3. Run `curl -sI <site>/` twice. The second answer must have `x-vercel-cache: HIT`. If not, the home page is no longer cached.
4. In Vercel, open **Settings**, then **Cron Jobs**. It must list three: elections at 09:00, and the reminders at 15:00 and 17:00. Do not press Run on the reminders, because that starts the real job.
5. Sign in with Google, and run `/ping` in the test Discord server.

Avoid deploying during the 09:00, 15:00 and 17:00 UTC hours, when the jobs run.

### The uptime branch

`uptime.yml` pushes its results to the branch `uptime-data` about every ten minutes. Vercel would deploy each push and use up the day's 100 deployments.

The branch does not contain `vercel.toml`, so the workflow adds a `vercel.json` that turns deployments off. It writes one at the root and one in `sites/web`, so it works whichever Root Directory the project has. Keep both.

## Rolling back

**First check the elections.** While a position with several winners is in voting or scheduled to open, do not roll back past the migration `00006_ranked_seats.sql`, and do not revert the code that came with it. Fix the problem with a new release, or close the election first.

The older code writes ballots without points, and the database refuses those on such a position. Voting would fail, and so would closing the election.

If you must roll back anyway, **first clear the election's opening and closing times**. Once a closing time passes, the older code fails on every elections page, on every vote and in the daily elections job, until the newer code is back. The ballots stay intact.

There are two ways back:

1. **Instant Rollback**, for a site that is down now. In Vercel, open **Deployments**, pick the last good production deployment and choose **Instant Rollback**. It takes seconds.
2. **Revert**, for a lasting fix. Run `git revert -m 1 <merge sha>`, open a PR and merge it.

Before and after:

- **A rollback restores code, not the database.** Every migration stays applied. Check that the old code works with the new schema.
- **Do not roll back past a security fix.** It would undo the fix.
- **Turn automatic promotion back on.** After an Instant Rollback, Vercel stops putting new deployments live until you do.
- **Run `bun run smoke`.** CI does not check a rollback.

## Reproducible build

The same source gives the same server file, byte for byte, on any machine. So you can check that what runs in production was built from this repository.

To compare, build the same commit with the command and settings in `vercel.toml`, and match the sha256 at the end of the backend's build log in Vercel.

| Setting | Why |
| --- | --- |
| `GOTOOLCHAIN=go1.27.5` | The exact Go version. Without it, a newer Go on Vercel's machine would win |
| `GOWORK=off` | Ignores any `go.work` file |
| `CGO_ENABLED=0` | No C compiler, so its version cannot change the result |
| `GOFLAGS=-mod=readonly` | Never edits `go.mod` or `go.sum` |
| `go mod verify` | Checks that the cached modules match `go.sum` |
| `-trimpath` | Leaves out the build machine's folders |
| `-ldflags="-s -w"` | Leaves out debug data, which makes the file about a third smaller. Error traces still show file and line |
| `-buildvcs=false` | Leaves out the commit and the time. The server reads its commit from Vercel instead |

- **To upgrade Go**, change `sites/backend/go.mod`, `sites/backend/tools/go.mod` and `vercel.toml` together.
- **To change a flag**, change `vercel.toml` and the test that pins it, `tests/repo/deploy.test.ts`.
- Use one `-ldflags` only. A second one replaces the first.

## The MCP server

`cmd/buzz-mcp` lets AI coding tools ask about this repository. `.mcp.json` starts it. [AGENTS.md](../AGENTS.md#mcp-server) describes its three tools and what to do if it starts too slowly.

It reads the code each time it is asked, so its answers are never out of date:

| It lists | From |
| --- | --- |
| Backend methods | The generated contract |
| Tables | The migrations |
| Pages and routes | The folders in `sites/web/src/app` |
| Discord commands | The bot's command registry |
| Migrations | The two migration folders |

Rules to keep if you change it:

- **It must never run the tests against a real database.** `buzz_check` refuses the `test` task unless `TEST_DATABASE_URL` is on this computer and is not the database in `.env`. The rules are strict because different programs read the same address differently. See `checks.go` and `checks_test.go`.
- **The commands it starts get no secrets.** It removes database addresses, tokens and passwords from their environment, and hides passwords in their output.
- **Answers stay short.** `budget.txt` caps their size, and `TestBudget` fails over a cap. Raise a cap only on purpose.
