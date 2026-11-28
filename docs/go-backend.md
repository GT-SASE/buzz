# Go backend

`sites/backend` is a Go service that will replace the TypeScript backend (`packages/api`, `packages/mcp`, the bot) one router at a time. Today it has two routes and the RPC mount, which refuses everyone. `vercel.toml` deploys it as the `backend` service of the buzz project, beside the Next app, once the project's Root Directory is switched to the repo root (see [P2 cutover](#p2-cutover)). Until that switch the project cannot build this config.

## What exists

The module is `github.com/GT-SASE/buzz/sites/backend`. Its dependencies are connect-go, protobuf-go and `connectrpc.com/validate` (which pulls in protovalidate), all for the RPC layer.

| Route | Answer |
| --- | --- |
| `GET /api/backend/version` | JSON `{"version", "commit"}`. The only public route (`vercel.toml` rewrites `/api/backend/*` here) |
| `GET /healthz` | `200 ok`, private |
| `POST /rpc/<package>.<Service>/<Method>` | a Connect call, private, see below |

`/healthz/db` is not here. It needs the database layer, which a later PR adds.

The server listens on `$PORT` and defaults to 3001. On SIGTERM or Ctrl-C it stops accepting connections and gives in-flight requests 10 seconds to finish.

`version` is `dev` unless the build sets it with `-ldflags "-X main.version=<MAJOR.MINOR.PATCH>"`. `commit` is the first 7 characters of `VERCEL_GIT_COMMIT_SHA`, as in `sites/web/build-version.ts`. Nothing sets `version` yet. Vercel's Go preset builds with its own flags, so the deployed service reports `dev`, and smoke compares `commit`. Passing the repo version in needs a build command for the service, which a later PR adds.

Go comes only from the `toolchain` line in `sites/backend/go.mod`. With `GOTOOLCHAIN=auto` (the default), any Go 1.21 or later downloads the pinned release. `sites/backend/package.json` holds the repo version and no dependencies, so Bun links the workspace and creates no `node_modules` there.

`sites/backend/tools/go.mod` pins golangci-lint and govulncheck with `tool` directives. It is a separate module so the service has no tool dependencies. Run a tool from `sites/backend` with `go tool -modfile=tools/go.mod <name>`. The first build of golangci-lint takes a few minutes.

## The contract and the RPC layer

`packages/contract` holds the API contract: `proto/buzz/v1/*.proto`, `buf.yaml` and `buf.gen.yaml`. `bun run --cwd packages/contract generate` writes Go to `sites/backend/internal/gen` and TypeScript to `packages/contract/src/gen`. Both are committed and CI regenerates them to check. `buf` and `protoc-gen-es` are pinned by `bun.lock`. `protoc-gen-go` and `protoc-gen-connect-go` are `tool` directives in `sites/backend/go.mod`, so they match the runtime the service links.

Every method sets `option (buzz.v1.access) = ACCESS_MEMBER | ACCESS_OFFICER | ACCESS_SUPER_ADMIN` (`options.proto`). It replaces `protectedProcedure`, `adminProcedure` and `superAdminProcedure`.

`internal/rpc` is the only way to serve a service. `Mux.Register` takes a closure that calls the generated `NewXServiceHandler` with the options it is given, and returns an error when a method has no access option or is streaming. `cmd/server` exits on that error. A closure that drops the options would mount an unguarded service, which `Register` cannot see: `TestRPCRefusesAnonymousCallers` in `cmd/server` posts anonymously to every method of every service in the registry, and fails when one answers anything but 401 under `/rpc` or exists anywhere else. The interceptors, outermost first:

1. `failures` turns a panic into an error, writes one `"event":"rpc.error"` line (README, "When something breaks") and decides what the client reads. A message reaches it only when `Refuse(code, message)` built it or it is protovalidate's violations. Any other Connect error keeps its code and shows "Request failed.", because a handler may wrap a driver error in NotFound. Anything that is not a Connect error, and Internal, Unknown or DataLoss errors, show "Internal server error.". The log line keeps the raw message.
2. `requireAccess` denies by default. It reads the method's access option and the caller from `Config.Authenticate`. With no `Authenticate` everyone is anonymous, so nothing answers until the session work adds one. The messages are the ones `trpc.ts` sends.
3. `connectrpc.com/validate` enforces protovalidate rules and answers `invalid_argument` with the violations.

Bodies over 5 MB are refused, and request compression is off: connect-go inflates the rest of an oversized gzip body just to report its size, so a 4.5 MB body would cost gigabytes of CPU before any interceptor runs. The services sit under `/rpc`, outside `/api/backend`, the cron paths and the Discord path, the only prefixes the public rewrites send here, so only a caller on the private binding reaches them. The root `vercel.toml` keeps it so: no rewrite to the backend may match `/rpc` or `/rpc/...` (`tests/repo/deploy.test.ts` checks it), and the P5 internal-secret check belongs in `Mux.ServeHTTP`, before the mux, so unauthenticated bytes are never decoded.

`internal/rpc/access.golden` lists every method of `buzz.v1` with its level. A test fails when it is stale: run `go test ./internal/rpc -update` and review the diff, because a lowered level is a security change.

The first message with a protovalidate rule needs three things beyond the annotation, found by trying it: `deps: [buf.build/bufbuild/protovalidate]` in `buf.yaml` (then `buf dep update`), `disable: [{module: buf.build/bufbuild/protovalidate}]` under `managed` in `buf.gen.yaml` so Go keeps protovalidate's own package, and `include_imports: true` on the `protoc-gen-es` plugin so `buf/validate/validate_pb.ts` is generated.

`createBackendClient(service, { baseUrl, headers })` in `packages/contract/src/client.ts` is the TypeScript side: JSON over fetch to `<baseUrl>/rpc`.

## Run it

From `sites/backend`, or through `bun run --cwd sites/backend <script>`:

| Script | Runs |
| --- | --- |
| `dev` | `go run ./cmd/server` |
| `typecheck` | `go vet ./... && go build ./...` |
| `lint` | `go tool -modfile=tools/go.mod golangci-lint run` |
| `test` | `go test -short ./...` |

`bun run check` from the repo root runs `lint`, `typecheck` and `test` here through turbo, with `**/*.go`, `go.mod` and `go.sum` as inputs (`sites/backend/turbo.json`). The `go` job in `.github/workflows/ci.yml` runs the same checks with `-race` on tests, then `go tool -modfile=tools/go.mod govulncheck ./...`.

## Deploying

One Vercel project, `buzz` (team `sasegt`, Hobby), builds both services from the repo-root `vercel.toml`. Services and the Go runtime are both Vercel betas.

| Where | Setting |
| --- | --- |
| `[services.frontend]` | `root = "sites/web/"`, `framework = "nextjs"`, the install and build commands the project used before (`cd ../.. && ...`), and a binding that injects the backend's private URL as `PRIVATE_API_URL` |
| `[services.backend]` | `root = "sites/backend/"`, `framework = "go"`. The Go preset takes `go.mod` from the service root and `cmd/server/main.go` as the entrypoint, so there is no `entrypoint` key (Vercel's own Next plus Go example on vercel.com/backends sets none either) |
| top level | `bunVersion`, `regions = ["cle1"]`, the three `[[crons]]`, `[env]` with `AUTH_REDIRECT_PROXY_URL`, and the `[[rewrites]]` |

Vercel's published schema (`https://openapi.vercel.sh/vercel.json`) lets a service object take `root`, `framework`, `runtime`, `entrypoint`, the install, build, dev and ignore commands, `outputDirectory`, `bindings`, `functions` and routing keys. It has no per-service `env`, `regions`, `bunVersion` or `crons`, and the docs say `framework`, `functions` and the commands are not valid at the top level once `services` is present. So the file puts each key where the schema allows it. `vercel.toml` was checked against that schema (a wrong service key fails it), and `tests/repo/deploy.test.ts` pins the shape.

The rewrites run in order and the first match wins. `/api/backend/(.*)` goes to the backend, which sees the original path and serves `/api/backend/version` itself. Everything else goes to the frontend, including the three cron paths, `/api/discord/interactions` and `/api/trpc`, so none of those moves in P2. The backend has no other public path. `/healthz` and the Connect services under `/rpc` answer a caller on the private binding only, because the catch-all sends `/rpc/...` and `/internal/...` to Next, which answers 404. `tests/repo/deploy.test.ts` fails if a rewrite sends either prefix to the backend. A later PR that gives Go another public path (the crons, the Discord endpoint) adds a rewrite above the catch-all and extends that test.

`vercel.toml` is the project's only config file. `uptime.yml` publishes the `uptime-data` branch with a `vercel.json` of `{ "git": { "deploymentEnabled": false } }` at the repo root and under `sites/web`, so the branch stays undeployed whichever Root Directory the project has. Ten-minute pushes would otherwise use up Hobby's 100 deployments a day.

The docs suggest both services share the project's environment variables (A6, unproven). If so, the Go service can see `DATABASE_URL`, `AUTH_SECRET` and the Discord secrets. It reads none of them yet. It uses `PORT` and `VERCEL_GIT_COMMIT_SHA`, which is the `commit` in `/api/backend/version`.

## P2 cutover

`vercel.toml` only builds with the project's **Root Directory** at the repo root. Today it is `sites/web`. The setting is the owner's to change and it applies to every deployment, so the switch has a fixed order. The PR stays a draft until the preview checks pass. The preview Vercel builds when the branch is pushed uses the old Root Directory and no `sites/web/vercel.json`, so it is expected to fail. Ignore it.

A deployment costs one of Hobby's 100 a day. The switch takes two (the preview redeploy and the production deploy). Keep a few spare for a rollback.

### Before the switch

1. Pick a quiet time: not an event day, and not in the 09:00, 15:00 or 17:00 UTC hours, when the crons fire anywhere in the hour.
2. Check the day's deployment count on the dashboard.
3. Put the root `vercel.json` on the `uptime-data` branch now, because `main` still holds the old workflow: `gh workflow run uptime.yml --ref feat/vercel-services`, wait for the run, then `git fetch origin uptime-data && git ls-tree -r --name-only origin/uptime-data` must list `vercel.json` and `sites/web/vercel.json`. Without it, the next ten-minute push after the switch would deploy.

### Switch and check the preview

4. Project Settings, Build and Deployment: set **Root Directory** to the repo root (empty). Clear any Build Command, Install Command or Output Directory override, since each service sets its own. Look at Framework Preset: if the first build says it cannot find Next.js, set the preset to Services (A13).
5. From now until the merge, nobody pushes to `main`. Its config is still `sites/web/vercel.json`, which a repo-root project does not read.
6. On the PR, open the newest preview deployment and choose Redeploy, with the build cache off.
7. Check the preview. It sits behind Deployment Protection, so use a logged-in browser or the project's bypass secret.
   - The build log shows both services. The backend log fetches go1.27.4 (A1, A8). The frontend install ran from the repo root (A10).
   - `GET <preview>/api/backend/version` answers `{"version":"dev","commit":"<first 7 of the PR head>"}` (A1, A6).
   - `POST <preview>/rpc/buzz.v1.AuthService/Whoami` and `GET <preview>/healthz` answer Next's 404, not a Go response.
   - `/`, `/events`, `/about` and `/portal/signin` render.
   - The deployment's function list shows the Next routes on the Bun runtime (A7).
8. If anything fails, go to Rollback, step 4.

### Merge and verify production

9. `gh pr merge <N> --merge`. This starts the production deploy.
10. Verify, in this order:
    - The production deploy builds both services.
    - Smoke passes. The `Smoke test production` workflow runs it with `SMOKE_COMMIT` set to the deployed commit. By hand it is `SMOKE_COMMIT=<merge sha> bun run smoke`. It includes `/api/backend/version` returning the first 7 characters of the merge SHA.
    - `/` is still a CDN HIT. Run `curl -sI https://buzzsase.vercel.app/` twice: the second `x-vercel-cache` must be `HIT`. `curl -s -o /dev/null -w '%{time_starttransfer}\n' https://buzzsase.vercel.app/` should stay near the 22 to 33 ms baseline (A11).
    - Settings, Cron Jobs lists three: `/api/cron/elections` at `0 9 * * *`, and `/api/cron/discord-reminders` at `0 15 * * *` and `0 17 * * *` (A3, A7). Do not press Run on the reminders cron.
    - Discord `/ping` answers on the club's test server.
    - Google sign-in works on production.
11. Branches cut before the merge still hold `sites/web/vercel.json` and no `vercel.toml`, so their previews fail on a repo-root project. Merge `main` into them.

### Rollback

1. **Instant Rollback.** If production is broken, open Deployments, pick the last good production deployment and choose Instant Rollback. It restores the pre-switch deployment in seconds. Vercel then stops promoting new deployments on its own, so re-enable that in the project settings once the next two steps are done.
2. **Root Directory back.** Set it to `sites/web`, and the Framework Preset back to Next.js if step 4 changed it.
3. **Revert the PR.** `git revert -m 1 <merge sha>`, then a PR and `gh pr merge`. That restores `sites/web/vercel.json` and the old smoke check, and the next production deploy builds the old layout.
4. If the preview check failed before the merge, only step 2 applies. Nothing was merged, and production never left its last deployment.

`uptime-data` needs nothing in any case, because it carries both `vercel.json` files.

## Assumptions to prove

The plan rests on these. The scratch-project spike (P1) was not run, so P2's preview and production deploys are their first test. Each stays unproven until its check in the cutover has passed. Tick it then.

| | Assumption | Checked in the P2 cutover by |
| --- | --- | --- |
| [ ] A1 | "project root" for `go.mod` means the service root (`sites/backend`). The Go preset also has to find `cmd/server/main.go` without an `entrypoint` key. If it does not, set `entrypoint = "cmd/server/main.go"`. | step 7, the backend build and `/api/backend/version` |
| [ ] A2 | A Go service can be the target of a binding. The docs only say a Go service cannot declare one. | step 7 shows the deploy accepts the binding. The first call over it is P5 |
| [ ] A3 | Top-level `crons` run in services mode and reach a service through the top-level rewrites. In P2 the crons reach Next through the catch-all. Reaching Go is first needed in P16. | step 10, Cron Jobs |
| [ ] A4 | A per-service `functions` `maxDuration` applies to the Go service. P2 sets none, so the Go service has Hobby's 300 s. | not exercised, needed by P26 |
| [ ] A5 | After the Go handler flushes a `Content-Length` response, Discord and curl on HTTP/1.1 and HTTP/2 get the whole reply while the handler keeps working, and the instance is not frozen until the handler returns. | not exercised, needed by P26 and P30 |
| [ ] A6 | Both services share the project's environment variables, and it is unknown whether they can be scoped per service. P2 reads one system variable in Go, `VERCEL_GIT_COMMIT_SHA`. | step 7, the `commit` field |
| [ ] A7 | `bunVersion`, `regions`, `crons` and `env` work at the top level in services mode, and the Next functions keep the Bun runtime. The schema allows them only there, and marks top-level `env` deprecated. The code pins `AUTH_REDIRECT_PROXY_URL` too, so a dropped `env` does not break sign-in. | steps 7 and 10 |
| [ ] A8 | Vercel's builder fetches go1.27.4. | step 7, the backend build log |
| [ ] A9 | The Neon pooler works with pgx statement caching. | not exercised, the service has no database layer until P3 |
| [ ] A10 | With the project's Root Directory at the repo root, the frontend's Bun workspace install works. The service's install and build commands have to start in the service root, so that `cd ../..` reaches the repo root. The docs do not say what directory they start in. | step 7, the frontend build log |
| [ ] A11 | `/` stays a CDN HIT after the move to services. | step 10 |
| [ ] A12 | A cold Go start plus a Neon compute wake fits Discord's 3 second limit. | not exercised, needed by P26 |
| [ ] A13 | The project's Framework Preset and dashboard overrides do not fight the services. The docs list a Services preset and do not say how it interacts with a service's `framework`. | step 4 |
