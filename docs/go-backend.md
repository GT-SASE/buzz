# Go backend

`sites/backend` is a Go service that will replace the TypeScript backend (`packages/api`, `packages/mcp`, the bot) one router at a time. Today it has two routes and the RPC mount, which refuses everyone. Vercel does not run it. The deployed project still builds `sites/web` alone.

## What exists

The module is `github.com/GT-SASE/buzz/sites/backend`. Its dependencies are connect-go, protobuf-go and `connectrpc.com/validate` (which pulls in protovalidate), all for the RPC layer.

| Route | Answer |
| --- | --- |
| `GET /api/backend/version` | JSON `{"version", "commit"}` |
| `GET /healthz` | `200 ok` |
| `POST /rpc/<package>.<Service>/<Method>` | a Connect call, see below |

`/healthz/db` is not here. It needs the database layer, which a later PR adds.

The server listens on `$PORT` and defaults to 3001. On SIGTERM or Ctrl-C it stops accepting connections and gives in-flight requests 10 seconds to finish.

`version` is `dev` unless the build sets it with `-ldflags "-X main.version=<MAJOR.MINOR.PATCH>"`. `commit` is the first 7 characters of `VERCEL_GIT_COMMIT_SHA`, as in `sites/web/build-version.ts`. Nothing sets `version` yet, because nothing deploys the service.

Go comes only from the `toolchain` line in `sites/backend/go.mod`. With `GOTOOLCHAIN=auto` (the default), any Go 1.21 or later downloads the pinned release. `sites/backend/package.json` holds the repo version and no dependencies, so Bun links the workspace and creates no `node_modules` there.

`sites/backend/tools/go.mod` pins golangci-lint and govulncheck with `tool` directives. It is a separate module so the service has no tool dependencies. Run a tool from `sites/backend` with `go tool -modfile=tools/go.mod <name>`. The first build of golangci-lint takes a few minutes.

## The contract and the RPC layer

`packages/contract` holds the API contract: `proto/buzz/v1/*.proto`, `buf.yaml` and `buf.gen.yaml`. `bun run --cwd packages/contract generate` writes Go to `sites/backend/internal/gen` and TypeScript to `packages/contract/src/gen`. Both are committed and CI regenerates them to check. `buf` and `protoc-gen-es` are pinned by `bun.lock`. `protoc-gen-go` and `protoc-gen-connect-go` are `tool` directives in `sites/backend/go.mod`, so they match the runtime the service links.

Every method sets `option (buzz.v1.access) = ACCESS_MEMBER | ACCESS_OFFICER | ACCESS_SUPER_ADMIN` (`options.proto`). It replaces `protectedProcedure`, `adminProcedure` and `superAdminProcedure`.

`internal/rpc` is the only way to serve a service. `Mux.Register` takes a closure that calls the generated `NewXServiceHandler` with the options it is given, and returns an error when a method has no access option or is streaming. `cmd/server` exits on that error. A closure that drops the options would mount an unguarded service, which `Register` cannot see: `TestRPCRefusesAnonymousCallers` in `cmd/server` posts anonymously to every method of every service in the registry, and fails when one answers anything but 401 under `/rpc` or exists anywhere else. The interceptors, outermost first:

1. `failures` turns a panic into an error, writes one `"event":"rpc.error"` line (README, "When something breaks") and decides what the client reads. A message reaches it only when `Refuse(code, message)` built it or it is protovalidate's violations. Any other Connect error keeps its code and shows "Request failed.", because a handler may wrap a driver error in NotFound. Anything that is not a Connect error, and Internal, Unknown or DataLoss errors, show "Internal server error.". The log line keeps the raw message.
2. `requireAccess` denies by default. It reads the method's access option and the caller from `Config.Authenticate`. With no `Authenticate` everyone is anonymous, so nothing answers until the session work adds one. The messages are the ones `trpc.ts` sends.
3. `connectrpc.com/validate` enforces protovalidate rules and answers `invalid_argument` with the violations.

Bodies over 5 MB are refused, and request compression is off: connect-go inflates the rest of an oversized gzip body just to report its size, so a 4.5 MB body would cost gigabytes of CPU before any interceptor runs. The services sit under `/rpc`, outside `/api/backend`, the cron paths and the Discord path, the only prefixes the public rewrites send here, so only a caller on the private binding reaches them. P2's root `vercel.toml` must keep it so: no rewrite `source` may match `/rpc` or `/rpc/...`, and the P5 internal-secret check belongs in `Mux.ServeHTTP`, before the mux, so unauthenticated bytes are never decoded.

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
