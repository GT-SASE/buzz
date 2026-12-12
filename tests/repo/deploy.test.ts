import { existsSync, readdirSync, readFileSync } from "node:fs";
import { describe, expect, it } from "bun:test";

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

describe("vercel deploy", () => {
  // Config lives in the project's variables and in Vercel's system variables
  // (SITE_URL and the Auth.js proxy derive from them: tests/web/public-config
  // .test.ts), so no value is written into this file.
  it("sets no environment variables of its own", () => {
    expect(vercel.env).toBeUndefined();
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
    // wrote it, which is packageManager's.
    const bun = pkg.packageManager.replace(/^bun@/, "");
    expect(bun).toMatch(/^1\.4\.\d+$/);
    expect(frontend.installCommand).toBe(
      `cd ../.. && git checkout -- bun.lock && bun x bun@${bun} install --frozen-lockfile`,
    );
    expect(pkg.scripts["vercel-build"]).toBe("bun scripts/vercel-build.mjs");

    // goose owns the migrations (P33), so the Next build no longer applies any.
    const script = readFileSync("scripts/vercel-build.mjs", "utf8");
    expect(script).not.toContain("db:migrate");
    expect(script).toContain("turbo run build --filter=@buzz/web");

    // The backend's own build replaces the Go preset's, so it migrates in
    // production only (a preview shares the production database), before it
    // builds the server, and a failed migration stops the build.
    const migrate = "go run ./cmd/buzzctl migrate up buzz";
    const build = "go build";
    expect(backend.buildCommand).toContain('if [ "$VERCEL_ENV" = production ]');
    expect(backend.buildCommand).toContain(migrate + "; fi && " + build);
    expect(backend.buildCommand).toContain("./cmd/server");
    expect(backend.buildCommand).toContain("VERCEL_OUTPUT_FILE");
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

  it("sends only /api/backend, /api/public, the two crons, the resume routes, the image routes, the calendar feed and an event's calendar file to the backend", () => {
    expect(vercel.rewrites.map((rewrite) => rewrite.source)).toEqual([
      "/api/backend/(.*)",
      "/api/cron/elections",
      "/api/cron/discord-reminders",
      "/api/portal/resume",
      "/api/portal/admin/members/(.*)/resume",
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
      "/api/portal/headshot",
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
    const otherKeys = /imageSizes|qualities|formats|minimumCacheTTL/;
    expect(otherKeys.test(nextConfig)).toBe(false);
    const nextDefaultImageSizes = [16, 32, 48, 64, 96, 128, 256, 384];
    expect(vercel.images?.sizes).toEqual(
      [...nextDefaultImageSizes, ...(deviceSizes ?? [])].sort((a, b) => a - b),
    );
    expect(vercel.images?.qualities).toEqual([75]);
    expect(vercel.images?.formats).toEqual(["image/webp"]);
    expect(vercel.images?.minimumCacheTTL).toBe(14400);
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
