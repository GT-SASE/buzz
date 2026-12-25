import {
  chmodSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, expect, it } from "bun:test";

import { turboBuildCommand } from "../../scripts/vercel-build.mjs";

type Service = {
  root: string;
  framework: string;
  installCommand?: string;
  buildCommand?: string;
  ignoreCommand?: string;
  bindings?: { type: string; service: string; format: string; env: string }[];
  functions?: Record<string, { maxDuration?: number }>;
};

type Vercel = {
  bunVersion: string;
  regions: string[];
  git?: { deploymentEnabled?: Record<string, boolean> };
  env?: Record<string, string>;
  crons: { path: string; schedule: string }[];
  services: { frontend: Service; backend: Service };
  images?: {
    sizes: number[];
    qualities: number[];
    formats: string[];
    minimumCacheTTL: number;
  };
  rewrites: { source: string; destination: { service: string } }[];
};

const vercel = Bun.TOML.parse(readFileSync("vercel.toml", "utf8")) as Vercel;
const { frontend, backend } = vercel.services;

/**
 * The service the first matching rewrite sends `pathname` to, as Vercel picks
 * it. A source here is a literal path with `(.*)` groups, which RegExp reads as
 * written. Another syntax (`:name`, `*`, `?`) needs a real path-to-regexp, so
 * it fails the test instead of matching wrongly.
 */
function serviceFor(pathname: string): string | undefined {
  for (const { source, destination } of vercel.rewrites) {
    expect(source).toMatch(/^(?:[\w/.-]|\(\.\*\))*$/);
    if (new RegExp(`^${source}$`).test(pathname)) return destination.service;
  }
  return undefined;
}

/**
 * A `go` that appends each call to a log, as the environment the build exported
 * and one [argument] each, and exits 1 when its first argument is $FAIL_ON. It
 * uses shell builtins only, so a PATH holding just its directory has no other
 * command, sha256sum included. `run` executes the backend's buildCommand under
 * sh with it first on the PATH.
 */
function fakeGoBuild() {
  const dir = mkdtempSync(join(tmpdir(), "backend-build-"));
  mkdirSync(join(dir, "out"));
  const log = join(dir, "calls.log");
  const out = join(dir, "out", "server");
  writeFileSync(
    join(dir, "go"),
    [
      "#!/bin/sh",
      `printf '%s' "$GOTOOLCHAIN $GOWORK $CGO_ENABLED $GOFLAGS:" >> '${log}'`,
      `for a in "$@"; do printf '[%s]' "$a" >> '${log}'; done`,
      `echo >> '${log}'`,
      'if [ "$1" = "$FAIL_ON" ]; then exit 1; fi',
      'if [ "$1" = build ]; then while [ $# -gt 0 ]; do',
      '  if [ "$1" = -o ]; then echo bytes > "$2"; fi',
      "  shift; done; fi",
      "",
    ].join("\n"),
  );
  chmodSync(join(dir, "go"), 0o755);

  const command = backend.buildCommand!;
  const toolchain = /export GOTOOLCHAIN=(\S+)/.exec(command)?.[1];
  const env = `${toolchain} off 0 -mod=readonly:`;
  return {
    dir,
    out,
    env,
    // What runs before the migration, which is the same in every environment.
    setup: [
      `${env}[version]`,
      `${env}[env][GOARCH][GOAMD64]`,
      `${env}[mod][verify]`,
    ],
    build: `${env}[build][-trimpath][-ldflags=-s -w][-buildvcs=false][-o][${out}][./cmd/server]`,
    run(opts: { vercelEnv?: string; failOn?: string; path?: string }) {
      rmSync(log, { force: true });
      rmSync(out, { force: true });
      const env: Record<string, string | undefined> = {
        ...process.env,
        PATH: opts.path ?? `${dir}:${process.env.PATH}`,
        VERCEL_OUTPUT_FILE: out,
        VERCEL_ENV: opts.vercelEnv,
        FAIL_ON: opts.failOn,
      };
      for (const name of ["VERCEL_ENV", "FAIL_ON"]) {
        if (env[name] === undefined) delete env[name];
      }
      const result = Bun.spawnSync([Bun.which("sh")!, "-c", command], { env });
      return {
        exitCode: result.exitCode,
        stdout: result.stdout.toString(),
        stderr: result.stderr.toString(),
        calls: existsSync(log)
          ? readFileSync(log, "utf8").trimEnd().split("\n")
          : [],
        built: existsSync(out),
      };
    },
    remove: () => rmSync(dir, { recursive: true, force: true }),
  };
}

describe("vercel deploy", () => {
  // Config lives in the project's variables and in Vercel's system variables
  // (SITE_URL and the Auth.js proxy derive from them: tests/web/public-config
  // .test.ts), so no value is written into this file.
  it("sets no environment variables of its own", () => {
    expect(vercel.env).toBeUndefined();
  });

  it("deploys main and no other branch", () => {
    expect(vercel.git?.deploymentEnabled).toEqual({ "**": false, main: true });
  });

  // Vercel skips a build when this exits 0 and builds when it exits 1.
  it.skipIf(!Bun.which("sh"))(
    "skips the build of a Dependabot branch and never of main",
    () => {
      expect(backend.ignoreCommand).toBe(frontend.ignoreCommand);
      const exitCodeFor = (ref: string | undefined) => {
        const env: Record<string, string | undefined> = {
          ...process.env,
          VERCEL_GIT_COMMIT_REF: ref,
        };
        if (ref === undefined) delete env.VERCEL_GIT_COMMIT_REF;
        return Bun.spawnSync(["sh", "-c", frontend.ignoreCommand!], { env })
          .exitCode;
      };

      expect(exitCodeFor("dependabot/bun/zod-4.2.0")).toBe(0);
      expect(exitCodeFor("dependabot/github_actions/actions/checkout-7")).toBe(
        0,
      );
      for (const ref of ["main", "fix/x", "feat/dependabot/x", "dependabot"]) {
        expect(exitCodeFor(ref)).toBe(1);
      }
      expect(exitCodeFor("")).toBe(1);
      expect(exitCodeFor(undefined)).toBe(1);
    },
  );

  it("builds the Next app, and migrates in the backend's production build", () => {
    expect(frontend.buildCommand).toContain("bun run vercel-build");
    expect(frontend.installCommand).toContain("frozen-lockfile");
    expect(vercel.bunVersion).toBe("1.4.x");

    const pkg = JSON.parse(readFileSync("package.json", "utf8")) as {
      packageManager: string;
      scripts: Record<string, string>;
    };

    // Vercel first runs a plain `bun install` of its own, with its default Bun
    // (1.3.x) before it reads bunVersion. That Bun fails on bun.lock ("Unknown
    // lockfile version"), resolves from scratch and saves another lockfile over
    // it. So the install puts the committed bun.lock back and runs the Bun that
    // wrote it, which is packageManager's. Every node_modules is removed first:
    // a frozen install leaves in place what the first install linked under a name
    // bun.lock lacks, a bin on the build's PATH included.
    // It is one minor ahead of bunVersion: Vercel's runtime offers no 1.5.x yet.
    const bun = pkg.packageManager.replace(/^bun@/, "");
    expect(bun).toMatch(/^1\.5\.\d+$/);
    expect(frontend.installCommand).toBe(
      `cd ../.. && git checkout -- bun.lock && rm -rf node_modules packages/*/node_modules sites/*/node_modules && bun x bun@${bun} install --frozen-lockfile`,
    );
    expect(pkg.scripts["vercel-build"]).toBe("bun scripts/vercel-build.mjs");

    // goose owns the migrations (P33), so the Next build no longer applies any.
    const script = readFileSync("scripts/vercel-build.mjs", "utf8");
    expect(script).not.toContain("db:migrate");
    expect(turboBuildCommand({ VERCEL_ENV: "preview" })).toBe(
      "bun x turbo run build --filter=@buzz/web",
    );

    // The backend's own build replaces the Go preset's, so it migrates in
    // production only (a preview shares the production database), before it
    // builds the server, and a failed migration stops the build.
    const migrate = "go run ./cmd/buzzctl migrate up buzz";
    const build = "go build";
    expect(backend.buildCommand).toContain('if [ "$VERCEL_ENV" = production ]');
    expect(backend.buildCommand).toContain(migrate + "; fi && " + build);
    expect(backend.buildCommand).toContain("./cmd/server");
    expect(backend.buildCommand).toContain("VERCEL_OUTPUT_FILE");
    // Stripped and path-free: half the zip Vercel stores and loads on a cold start.
    expect(backend.buildCommand).toContain(
      'go build -trimpath -ldflags="-s -w" ',
    );
    // A second -ldflags would replace the first and drop -s -w.
    expect(backend.buildCommand?.match(/-ldflags/g)).toHaveLength(1);
    expect(frontend.buildCommand).not.toContain("migrate");

    const ci = readFileSync(".github/workflows/ci.yml", "utf8");
    expect(ci).toContain("bun run vercel-build");

    // The baselines are what a fresh database is built from.
    for (const set of ["buzz", "bot"]) {
      expect(
        existsSync(`sites/backend/db/migrations/${set}/00001_baseline.sql`),
      ).toBe(true);
    }
    // The TypeScript backend is gone (P34); the migrations are goose's alone.
    for (const dir of [
      "packages/api",
      "packages/db",
      "packages/mcp",
      "sites/discord-bot",
    ]) {
      expect(existsSync(dir), dir).toBe(false);
    }
  });

  // Turbo's Remote Cache is unsigned (`remoteCache.signature` stays off), so an
  // entry is trusted by its hash alone, and the token that writes it is in the
  // same-repo PR CI jobs and in every preview build, which runs branch code. A
  // production build must not replay one: `--cache=local:rw` is no remote read
  // and no remote write. Only a Vercel preview and CI keep the Remote Cache, so
  // a build that cannot tell where it runs (VERCEL_ENV unset) stays local.
  it("builds with the Remote Cache only on a preview or in CI", () => {
    const base = "bun x turbo run build --filter=@buzz/web";
    for (const env of [
      { VERCEL_ENV: "production" },
      { VERCEL_ENV: "development" },
      { VERCEL_ENV: "production", GITHUB_ACTIONS: "false" },
      {},
    ]) {
      expect(turboBuildCommand(env), JSON.stringify(env)).toBe(
        `${base} --cache=local:rw`,
      );
    }
    for (const env of [{ VERCEL_ENV: "preview" }, { GITHUB_ACTIONS: "true" }]) {
      expect(turboBuildCommand(env), JSON.stringify(env)).toBe(base);
    }
  });

  // POSIX only, like the Linux build image it stands in for: the fake `bun` is
  // an `sh` script on a `:`-separated PATH. On Windows execSync's cmd.exe finds
  // the real Bun instead and starts a real turbo build.
  it.skipIf(process.platform === "win32" || !Bun.which("sh"))(
    "runs the turbo command as a script, with the flag off a preview",
    () => {
      const dir = mkdtempSync(join(tmpdir(), "vercel-build-"));
      try {
        // A `bun` that only records its arguments, first on the PATH of the
        // `sh -c` that the script's execSync starts.
        const log = join(dir, "calls.log");
        writeFileSync(
          join(dir, "bun"),
          ["#!/bin/sh", `echo "$*" >> '${log}'`, ""].join("\n"),
        );
        chmodSync(join(dir, "bun"), 0o755);

        const run = (vercelEnv: string | undefined) => {
          rmSync(log, { force: true });
          const env: Record<string, string | undefined> = {
            ...process.env,
            PATH: `${dir}:${process.env.PATH}`,
            VERCEL_ENV: vercelEnv,
          };
          delete env.GITHUB_ACTIONS;
          if (vercelEnv === undefined) delete env.VERCEL_ENV;
          const result = Bun.spawnSync(
            [process.execPath, "scripts/vercel-build.mjs"],
            { env },
          );
          expect(result.exitCode).toBe(0);
          return readFileSync(log, "utf8").trimEnd().split("\n");
        };

        expect(run("production")).toEqual([
          "x turbo run build --filter=@buzz/web --cache=local:rw",
        ]);
        expect(run("preview")).toEqual([
          "x turbo run build --filter=@buzz/web",
        ]);
        expect(run(undefined)).toEqual([
          "x turbo run build --filter=@buzz/web --cache=local:rw",
        ]);
      } finally {
        rmSync(dir, { recursive: true, force: true });
      }
    },
  );

  // Vercel's first `bun install` (see the comment on installCommand in
  // vercel.toml) has no lockfile it can read, so it takes whatever npm serves
  // and would run the lifecycle script of any package on Bun's built-in trust
  // list: today @bufbuild/buf's postinstall (it only checks the platform binary,
  // which bin/buf finds without it). sharp is on that list too (Next lists it as an optional dependency), but 0.35 has no
  // install script: it loads its prebuilt @img/sharp-* package. An explicit empty
  // list replaces the built-in one.
  it("keeps the unpinned first install from running any dependency's scripts", () => {
    const pkg = JSON.parse(readFileSync("package.json", "utf8")) as {
      trustedDependencies?: string[];
    };
    expect(pkg.trustedDependencies).toEqual([]);
    // With the root package.json present, as at every install this repo runs
    // (CI and Vercel's installCommand, both at the root), it decides: Bun 1.4.5
    // with `[]` there and the field gone from the lock, as Dependabot writes it,
    // runs no script and does not fall back to the built-in list, and a lock that
    // names a package does not trust it. An install without the root package.json
    // (a pruned or Docker install) reads the lock's list instead
    // (bun-types docs/pm/lifecycle.mdx); add one, and require the field here
    // again. Until then the lock may omit it, but must not list anything. It is
    // parsed, not matched, so no formatting can hide an entry.
    const lock = JSON.parse(
      readFileSync("bun.lock", "utf8").replace(/,(\s*[}\]])/g, "$1"),
    ) as { trustedDependencies?: string[] };
    expect(lock.trustedDependencies ?? []).toEqual([]);
  });

  // The same source must give the same bytes (docs/go-backend.md#reproducible-build):
  // the Go is exact, the build sees one module and no C compiler, and the binary
  // holds no path and no commit. The go-repro job in ci.yml builds twice with the
  // same environment and flags and compares the sha256.
  it("pins the backend's Go and flags so the same source builds the same binary", () => {
    const command = backend.buildCommand ?? "";
    const toolchain = (file: string) =>
      /^toolchain (go\S+)$/m.exec(readFileSync(file, "utf8"))?.[1];
    const env = "GOWORK=off CGO_ENABLED=0 GOFLAGS=-mod=readonly";
    const pinned = /^export GOTOOLCHAIN=(go\d+\.\d+\.\d+)/.exec(command)?.[1];

    // An exact version: the toolchain line is only a minimum under `auto`, so a
    // newer Go on Vercel's image would win without it.
    expect(pinned).toBeDefined();
    expect(pinned).toBe(toolchain("sites/backend/go.mod"));
    expect(pinned).toBe(toolchain("sites/backend/tools/go.mod"));
    expect(command).toContain(` ${env};`);

    // The module cache is checked before anything is compiled, and the binary
    // carries no commit, time or dirty flag (nothing reads debug.ReadBuildInfo;
    // the commit is VERCEL_GIT_COMMIT_SHA at runtime).
    expect(command.indexOf("go mod verify")).toBeGreaterThan(-1);
    expect(command.indexOf("go mod verify")).toBeLessThan(
      command.indexOf("go run"),
    );
    expect(command).toContain(
      'go build -trimpath -ldflags="-s -w" -buildvcs=false -o "$OUT" ./cmd/server',
    );
    // Only a log line: it runs after the migration, so it must not fail a
    // deploy, and the braces keep a failed build failing.
    expect(command).toEndWith('&& { sha256sum "$OUT" || true; }');
    expect(readFileSync("sites/backend/cmd/server/main.go", "utf8")).toContain(
      "VERCEL_GIT_COMMIT_SHA",
    );

    // CI builds with the same environment and flags, and the Go of go.mod.
    const ci = readFileSync(".github/workflows/ci.yml", "utf8");
    expect(ci).toContain(` ${env}`);
    expect(ci).toContain(
      'go build -trimpath -ldflags="-s -w" -buildvcs=false -o "$2/$cmd"',
    );
    expect(ci).toContain("sed -n 's/^toolchain //p' go.mod");
    expect(ci).toContain("go mod verify");
  });

  // Runs the command under sh with a `go` that records each call, so what is
  // pinned here is what the shell really passes: one -ldflags argument, the
  // environment every call sees, and a migration in production only.
  it.skipIf(
    process.platform === "win32" || !Bun.which("sh") || !Bun.which("sha256sum"),
  )("runs the backend build in order, migrating in production only", () => {
    const fake = fakeGoBuild();
    try {
      for (const vercelEnv of ["production", "preview", undefined]) {
        const result = fake.run({ vercelEnv });
        expect(result.exitCode, result.stderr).toBe(0);
        const migrate =
          vercelEnv === "production"
            ? [`${fake.env}[run][./cmd/buzzctl][migrate][up][buzz]`]
            : [];
        expect(result.calls).toEqual([...fake.setup, ...migrate, fake.build]);
        // The last line is sha256sum of the binary the build made. A preview
        // shares the production database and never migrates.
        expect(result.stdout).toContain(`  ${fake.out}\n`);
      }
    } finally {
      fake.remove();
    }
  });

  // The steps are joined with && so that a failure stops the build, and the
  // sha256 line, which comes last and only informs, never fails it. A missing
  // sha256sum is run with a PATH that holds nothing but the fake go.
  it.skipIf(process.platform === "win32" || !Bun.which("sh"))(
    "stops the backend build at the first failing step, and a missing sha256sum fails nothing",
    () => {
      const fake = fakeGoBuild();
      const migrate = `${fake.env}[run][./cmd/buzzctl][migrate][up][buzz]`;
      try {
        for (const [vercelEnv, failOn, ran] of [
          ["production", "mod", fake.setup],
          ["preview", "mod", fake.setup],
          ["production", "run", [...fake.setup, migrate]],
          ["production", "build", [...fake.setup, migrate, fake.build]],
          ["preview", "build", [...fake.setup, fake.build]],
        ] as const) {
          const result = fake.run({ vercelEnv, failOn });
          const name = `${vercelEnv} with go ${failOn} failing`;
          expect(result.exitCode, name).not.toBe(0);
          expect(result.calls, name).toEqual([...ran]);
          // No later step ran, and no hash was printed for a binary that is not there.
          expect(result.built, name).toBe(false);
          expect(result.stdout, name).toBe("");
        }

        const noSha = fake.run({ vercelEnv: "preview", path: fake.dir });
        expect(noSha.exitCode, noSha.stderr).toBe(0);
        expect(noSha.calls).toEqual([...fake.setup, fake.build]);
        expect(noSha.built).toBe(true);
      } finally {
        fake.remove();
      }
    },
  );

  it("builds the web app and the Go backend as two services in cle1", () => {
    expect(Object.keys(vercel.services).sort()).toEqual([
      "backend",
      "frontend",
    ]);
    expect(frontend.root).toBe("sites/web/");
    expect(frontend.framework).toBe("nextjs");
    expect(backend.root).toBe("sites/backend/");
    expect(backend.framework).toBe("go");
    expect(vercel.regions).toEqual(["cle1"]);

    // The Go preset looks for go.mod in the service root and for this entrypoint.
    expect(existsSync("sites/backend/go.mod")).toBe(true);
    expect(existsSync("sites/backend/cmd/server/main.go")).toBe(true);

    expect(frontend.bindings).toEqual([
      {
        type: "service",
        service: "backend",
        format: "url",
        env: "PRIVATE_API_URL",
      },
    ]);
    expect(backend.bindings).toBeUndefined();
  });

  it("keeps to one config file, and no build keys outside a service", () => {
    expect(existsSync("vercel.json")).toBe(false);
    expect(existsSync("sites/web/vercel.json")).toBe(false);
    // Vercel rejects these at the top level once `services` is present.
    for (const key of [
      "functions",
      "installCommand",
      "buildCommand",
      "devCommand",
      "ignoreCommand",
      "outputDirectory",
      "framework",
    ]) {
      expect(vercel).not.toHaveProperty(key);
    }
  });

  it("sends only /api/backend, /api/public, the two crons, the resume routes, the upload routes, the image routes, the calendar feed and an event's calendar file to the backend", () => {
    expect(vercel.rewrites.map((rewrite) => rewrite.source)).toEqual([
      "/api/backend/(.*)",
      "/api/cron/elections",
      "/api/cron/discord-reminders",
      "/api/portal/resume",
      "/api/portal/admin/members/(.*)/resume",
      "/api/portal/headshot",
      "/api/admin/page-image",
      "/board/photo/(.*)",
      "/page-image/(.*)",
      "/api/public/(.*)",
      "/events.ics",
      "/events/(.*)/calendar.ics",
      "/(.*)",
    ]);
    expect(serviceFor("/api/backend/version")).toBe("backend");
    expect(serviceFor("/api/cron/elections")).toBe("backend");
    expect(serviceFor("/api/cron/discord-reminders")).toBe("backend");
    expect(serviceFor("/api/portal/resume")).toBe("backend");
    expect(serviceFor("/api/portal/admin/members/m1/resume")).toBe("backend");
    expect(serviceFor("/api/portal/headshot")).toBe("backend");
    expect(serviceFor("/api/admin/page-image")).toBe("backend");
    expect(serviceFor("/board/photo/9f1c")).toBe("backend");
    expect(serviceFor("/page-image/9f1c")).toBe("backend");
    expect(serviceFor("/api/public/buzz.v1.PublicService/Announcement")).toBe(
      "backend",
    );
    expect(serviceFor("/events.ics")).toBe("backend");
    expect(
      serviceFor("/events/11111111-1111-4111-8111-000000000001/calendar.ics"),
    ).toBe("backend");
    // The feed is Go's, with no Next route left behind to answer if the rewrite goes.
    expect(
      readFileSync("sites/backend/cmd/server/events_ics.go", "utf8"),
    ).toContain('"/events.ics"');
    expect(existsSync("sites/web/src/app/events.ics")).toBe(false);
    // So is one event's file, and no Next route sits at its address: nothing under
    // /events/[id] is called calendar.ics, and no catch-all under it would take it.
    expect(
      readFileSync("sites/backend/cmd/server/event_ics.go", "utf8"),
    ).toContain('"/events/:id/calendar.ics"');
    const underEvent = readdirSync("sites/web/src/app/(marketing)/events/[id]");
    expect(underEvent).not.toContain("calendar.ics");
    expect(
      underEvent.filter((name) => name.startsWith("[...")),
      "catch-all",
    ).toEqual([]);
    for (const path of [
      // The board page itself stays Next's; only the photos under it are Go's.
      "/board",
      "/board/photo",
      "/board/photos/x",
      "/page-image",
      // Only the feed itself: nothing below it, and no other page of /events.
      "/events.ics/x",
      "/events",
      "/events/abc",
      // The page, its share card and the month view stay Next's; only the file is Go's.
      "/events/abc/card",
      "/events/month/2026-11",
      "/events/abc/calendar.ics/x",
      "/events/abc/calendar",
      "/events/calendar.ics",
      "/",
      "/portal/signin",
      "/portal/resume",
      "/api/portal/headshot/x",
      "/api/admin",
      "/api/admin/page-image/x",
      "/api/admin/rpc",
      "/api/portal/resume/x",
      "/api/portal/admin/members/m1",
      "/api/portal/admin/members/m1/resume/x",
      "/api/rpc/buzz.v1.EventService/GetById",
      "/api/public",
      "/api/publicity",
      // Discord's endpoint stays the Next relay (P30: A5 and A12 are unproven), and
      // reaches Go over the binding, never through a public rewrite.
      "/api/discord/interactions",
      "/api/cron/elections/run",
      "/api/cron/discord-reminders/run",
      "/healthz",
    ]) {
      expect(serviceFor(path)).toBe("frontend");
    }
    expect(vercel.rewrites.at(-1)).toEqual({
      source: "/(.*)",
      destination: { service: "frontend" },
    });
  });

  it("serves the resume routes from Go, with no Next route left to answer if the rewrite goes", () => {
    // Both read the Auth.js cookie in Go (internal/auth, cmd/server/resume.go),
    // so the Go route is the only one: a Next route behind a lost rewrite would
    // answer with another rule set.
    const routes = readFileSync("sites/backend/cmd/server/resume.go", "utf8");
    expect(routes).toContain('"/api/portal/resume"');
    expect(routes).toContain('"/api/portal/admin/members/:id/resume"');
    for (const file of [
      "sites/web/src/app/api/portal/resume/route.ts",
      "sites/web/src/app/api/portal/admin/members/[id]/resume/route.ts",
      "sites/web/src/lib/resume.ts",
    ]) {
      expect(existsSync(file), file).toBe(false);
    }
  });

  it("serves the headshot and page-image uploads from Go, with no Next route left to answer if the rewrite goes", () => {
    // Both read the Auth.js cookie and re-encode the image in Go
    // (cmd/server/uploads.go, internal/imageproc), and sharp is gone from the web app.
    const routes = readFileSync("sites/backend/cmd/server/uploads.go", "utf8");
    expect(routes).toContain('"/api/portal/headshot"');
    expect(routes).toContain('"/api/admin/page-image"');
    for (const file of [
      "sites/web/src/app/api/portal/headshot/route.ts",
      "sites/web/src/app/api/admin/page-image/route.ts",
      "sites/web/src/lib/image-upload.ts",
      "sites/web/src/lib/headshot.ts",
      "sites/web/src/lib/page-image.ts",
      "sites/web/src/rpc/upload.ts",
    ]) {
      expect(existsSync(file), file).toBe(false);
    }
    const web = JSON.parse(readFileSync("sites/web/package.json", "utf8")) as {
      dependencies: Record<string, string>;
    };
    expect(web.dependencies).not.toHaveProperty("sharp");
  });

  it("serves the image routes from Go, with no Next route left behind", () => {
    const images = readFileSync("sites/backend/cmd/server/images.go", "utf8");
    for (const dir of ["/board/photo", "/page-image"]) {
      expect(images).toContain(`"${dir}/"`);
      expect(
        existsSync(`sites/web/src/app/(marketing)${dir}/[id]/route.ts`),
      ).toBe(false);
    }
  });

  it("keeps /rpc and /internal off the public rewrites", () => {
    // The Connect services and the internal endpoints answer a caller on the
    // private binding only. A public path to them would skip the web app's
    // session check, so no backend source may match them.
    for (const path of [
      "/rpc",
      "/rpc/",
      "/rpc/buzz.v1.AuthService/Whoami",
      "/internal",
      "/internal/discord/interactions",
      "/internal/discord/deferred",
      "/internal/election/announcements/drain",
    ]) {
      expect(serviceFor(path)).toBe("frontend");
    }
  });

  it("sends /api/public to the one mount that has no secret, and nothing else of the backend's is public RPC", () => {
    // The rewrite is Go's rpc.PublicPrefix. Only PublicService is registered on
    // it, and an ACCESS_PUBLIC method on no other mount (TestAccessGolden and
    // cmd/server's TestPublicMountServesOnlyPublicMethodsAndRPCServesNone).
    expect(readFileSync("sites/backend/internal/rpc/mux.go", "utf8")).toContain(
      'const PublicPrefix = "/api/public"',
    );
    const sources = vercel.rewrites
      .filter((rewrite) => rewrite.destination.service === "backend")
      .map((rewrite) => rewrite.source);
    expect(sources.filter((source) => source.includes("public"))).toEqual([
      "/api/public/(.*)",
    ]);
    // And /rpc is still no rewrite's.
    expect(serviceFor("/rpc/buzz.v1.PublicService/Announcement")).toBe(
      "frontend",
    );
  });

  it("reaches the backend over the private binding only", () => {
    // Vercel injects PRIVATE_API_URL at runtime. A value set here would replace
    // the private address with a public one, and the session cookie and the
    // internal secret travel in the headers of every call.
    expect(frontend.bindings?.map((binding) => binding.env)).toEqual([
      "PRIVATE_API_URL",
    ]);
    expect(
      readFileSync("vercel.toml", "utf8")
        .split("\n")
        .some((line) => /^\s*PRIVATE_API_URL\s*=\s*"https?:/.test(line)),
    ).toBe(false);
  });

  it("keeps the 60 s the routes that call the backend have, and gives the backend as much", () => {
    // maxDuration is set in each route's code, so the move to Services leaves it
    // where it was. The backend's own limit is Hobby's 300 s while no `functions`
    // setting names one, and a setting added later must not go under 60.
    for (const file of [
      "sites/web/src/app/api/rpc/[...path]/route.ts",
      "sites/web/src/app/api/discord/interactions/route.ts",
      "sites/web/src/app/portal/(member)/elections/page.tsx",
      "sites/web/src/app/portal/(member)/admin/elections/page.tsx",
    ]) {
      expect(readFileSync(file, "utf8")).toContain(
        "export const maxDuration = 60;",
      );
    }
    const functions = backend.functions ?? {};
    for (const [pattern, config] of Object.entries(functions)) {
      expect(config.maxDuration ?? 60, pattern).toBeGreaterThanOrEqual(60);
    }
  });

  it("turns Vercel's image optimizer on with the sizes next/image asks for", () => {
    // With services Vercel does not lift the frontend's image config to the
    // project, and /_next/image is a 404 without a project-level one.
    const nextConfig = readFileSync("sites/web/next.config.ts", "utf8");
    const deviceSizes = /deviceSizes:\s*\[([^\]]*)\]/
      .exec(nextConfig)?.[1]
      ?.split(",")
      .map((size) => Number(size.trim()));
    expect(deviceSizes?.length).toBeGreaterThan(0);
    expect(/imageSizes:|formats:/.test(nextConfig)).toBe(false);
    const nextDefaultImageSizes = [16, 32, 48, 64, 96, 128, 256, 384];
    expect(vercel.images?.sizes).toEqual(
      [...nextDefaultImageSizes, ...(deviceSizes ?? [])].sort((a, b) => a - b),
    );
    // 75 is what pages from before the change still ask for.
    expect(nextConfig).toContain("qualities: [85],");
    expect(vercel.images?.qualities).toEqual([75, 85]);
    expect(vercel.images?.formats).toEqual(["image/webp"]);
    expect(nextConfig).toContain("minimumCacheTTL: 604800,");
    expect(vercel.images?.minimumCacheTTL).toBe(604800);
  });

  it("schedules each cron on a route its service serves", () => {
    expect(vercel.crons).toEqual([
      { path: "/api/cron/elections", schedule: "0 9 * * *" },
      { path: "/api/cron/discord-reminders", schedule: "0 15 * * *" },
      { path: "/api/cron/discord-reminders", schedule: "0 17 * * *" },
    ]);
    for (const { path } of vercel.crons) {
      // Both are Go's routes, with no Next route left behind to answer if the
      // rewrite goes.
      expect(serviceFor(path)).toBe("backend");
      const handler = path === "/api/cron/elections" ? "cron.go" : "botcron.go";
      expect(
        readFileSync(`sites/backend/cmd/server/${handler}`, "utf8"),
      ).toContain(`"${path}"`);
      expect(existsSync(`sites/web/src/app${path}/route.ts`)).toBe(false);
    }
  });
});
