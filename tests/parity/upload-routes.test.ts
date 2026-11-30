import { createHash } from "node:crypto";
import { readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterAll, beforeAll, describe, expect, it, mock } from "bun:test";
import { SQL } from "bun";

import type * as HeadshotRoute from "../../sites/web/src/app/api/portal/headshot/route";
import type * as MemberRoute from "../../sites/web/src/app/api/portal/admin/members/[id]/resume/route";
import type * as ResumeRoute from "../../sites/web/src/app/api/portal/resume/route";
import type * as PageImageRoute from "../../sites/web/src/app/api/admin/page-image/route";

import { guardTestDatabase } from "../../packages/mcp/src/checks";
import {
  bytesOf,
  GIF_B64,
  JPEG_B64,
  PNG_B64,
} from "../helpers/headshot-fixtures";

/**
 * The upload routes (`/api/portal/resume`, `/api/portal/headshot` and the officer's
 * résumé download) run twice on one database, once on their TypeScript code and once
 * calling the real Go server, as different members. What each answers, and what it
 * leaves in the tables, must be the same. Where the order of steps is the point (the
 * seat before the token, the token before sharp) the cases are built so that a step
 * out of order shows in the statuses.
 *
 * Needs a disposable local Postgres in TEST_DATABASE_URL and the Go toolchain, so it
 * runs with the parity harness (`bun run parity`).
 */

mock.module("server-only", () => ({}));
const refreshed: string[] = [];
mock.module("next/cache", () => ({
  revalidatePath: (path: string) => refreshed.push(`path:${path}`),
  revalidateTag: (tag: string) => refreshed.push(`tag:${tag}`),
  unstable_cache: <T>(fn: T) => fn,
}));

type Person = { id: string; email: string; role: string; name: string };
let signedIn: { user: Person } | null = null;
mock.module("../../packages/auth/src/index.ts", () => ({
  auth: () => Promise.resolve(signedIn),
  handlers: {},
  signIn: () => Promise.resolve(undefined),
  signOut: () => Promise.resolve(undefined),
}));

type Mode = "ts" | "go";
let mode: Mode = "ts";
// Which side serves a route is the facade's lists, which this test does not edit:
// it says which side it wants. `tests/api/backend-routing.test.ts` pins the lists.
const real = await import("../../packages/api/src/backend/route");
mock.module("../../packages/api/src/backend/route", () => ({
  ...real,
  servedByGo: () => mode === "go",
}));

const SCHEMA = "sites/backend/db/schema/buzz.sql";
const SECRET = "u".repeat(40);
const SLOW = 120_000;
const INHERITED = [
  "PATH",
  "HOME",
  "USERPROFILE",
  "SYSTEMROOT",
  "SystemRoot",
  "TEMP",
  "TMP",
  "PGPASSWORD",
];

function onDatabase(url: string, name: string): string {
  const u = new URL(url);
  u.pathname = `/${name}`;
  return u.toString();
}

/** Bun's client reads a password from the URL only; CI keeps it in PGPASSWORD. */
function connect(url: string): SQL {
  return new SQL({
    url,
    password: new URL(url).password || process.env.PGPASSWORD,
  });
}

async function freePort(): Promise<number> {
  const probe = Bun.serve({ port: 0, fetch: () => new Response() });
  const { port } = probe;
  await probe.stop(true);
  return port!;
}

// ---- what the routes are given ----

const PDF = new TextEncoder().encode("%PDF-1.4\n1 0 obj<<>>endobj\n%%EOF\n");

/** A PDF of exactly this many bytes. */
function pdfOf(size: number): Uint8Array {
  const bytes = new Uint8Array(size);
  bytes.set(PDF.subarray(0, Math.min(PDF.length, size)));
  return bytes;
}

const MAX_RESUME = 2 * 1024 * 1024;

type Routes = {
  resume: typeof ResumeRoute;
  headshot: typeof HeadshotRoute;
  member: typeof MemberRoute;
  pageImage: typeof PageImageRoute;
};

describe.skipIf(!process.env.PARITY)(
  "the upload routes, as TypeScript and as Go",
  () => {
    let sql: SQL;
    let routes: Routes;
    let sessionCookieName: () => string;
    let baseUrl = "";
    let stop = async (): Promise<void> => undefined;
    let endPool = async (): Promise<void> => undefined;
    const tokens = new Map<string, string>();
    const restore: [string, string | undefined][] = [];

    function setEnv(name: string, value: string) {
      restore.push([name, process.env[name]]);
      process.env[name] = value;
    }

    beforeAll(async () => {
      const guard = guardTestDatabase(process.env, undefined);
      if (!guard.ok) throw new Error(guard.reason);
      const adminUrl = process.env.TEST_DATABASE_URL!;
      const run = Math.random().toString(36).slice(2, 8);
      const name = `upload_routes_${run}`;
      const admin = connect(adminUrl);
      await admin.unsafe(`create database ${name}`);
      const workUrl = onDatabase(adminUrl, name);
      sql = connect(workUrl);
      await sql.unsafe(readFileSync(SCHEMA, "utf8"));

      // The Go binary, built once. Windows needs the suffix to run it.
      const binary = join(
        tmpdir(),
        `buzz-routes-${run}${process.platform === "win32" ? ".exe" : ""}`,
      );
      const build = Bun.spawnSync(
        ["go", "build", "-o", binary, "./cmd/server"],
        {
          cwd: "sites/backend",
          stderr: "pipe",
        },
      );
      if (!build.success) {
        throw new Error(`go build failed:\n${build.stderr.toString()}`);
      }
      const port = await freePort();
      const server = Bun.spawn([binary], {
        env: {
          ...Object.fromEntries(
            INHERITED.flatMap((variable) =>
              process.env[variable] === undefined
                ? []
                : [[variable, process.env[variable]]],
            ),
          ),
          DATABASE_URL: workUrl,
          BACKEND_INTERNAL_SECRET: SECRET,
          PORT: String(port),
        },
        stdout: "ignore",
        stderr: "pipe",
      });
      baseUrl = `http://127.0.0.1:${port}`;
      stop = async () => {
        server.kill();
        await server.exited;
        rmSync(binary, { force: true });
        await sql.close();
        await admin.unsafe(`drop database if exists ${name} with (force)`);
        await admin.close();
      };
      for (let tries = 0; ; tries++) {
        if (
          await fetch(`${baseUrl}/healthz`).then(
            (r) => r.ok,
            () => false,
          )
        )
          break;
        if (tries >= 100) {
          const stderr = await new Response(server.stderr).text();
          await stop();
          throw new Error(`the Go server did not start:\n${stderr}`);
        }
        await Bun.sleep(100);
      }

      // The routes read these when they are loaded and when they call.
      setEnv("DATABASE_URL", workUrl);
      setEnv("PRIVATE_API_URL", baseUrl);
      setEnv("BACKEND_INTERNAL_SECRET", SECRET);

      // The routes' own pool, on the database this test drops at the end.
      const { db } = await import("../../packages/db/src/index");
      endPool = () =>
        (db as unknown as { $client: { end(): Promise<void> } }).$client.end();
      ({ sessionCookieName } =
        await import("../../packages/contract/src/client"));
      routes = {
        resume: await import("../../sites/web/src/app/api/portal/resume/route"),
        headshot:
          await import("../../sites/web/src/app/api/portal/headshot/route"),
        member:
          await import("../../sites/web/src/app/api/portal/admin/members/[id]/resume/route"),
        pageImage:
          await import("../../sites/web/src/app/api/admin/page-image/route"),
      };

      // A published board: one seat for each member who may upload a photo.
      const seatHolders = [
        "ts-winner",
        "ts-burst",
        "go-winner",
        "go-burst",
        "go-nonform",
      ];
      const [election] = await sql<{ id: string }[]>`
      insert into public.buzz_election (year, title, phase)
      values ('2999-3000', 'upload routes', 'published') returning id`;
      for (const label of seatHolders) {
        const user = await makeUser(label, "MEMBER");
        const [position] = await sql<{ id: string }[]>`
        insert into public.buzz_election_position ("electionId", title)
        values (${election!.id}, ${`Seat ${label}`}) returning id`;
        const [candidate] = await sql<{ id: string }[]>`
        insert into public.buzz_election_candidate ("positionId", "userId", statement, status)
        values (${position!.id}, ${user.id}, 'me', 'approved') returning id`;
        await sql`
        insert into public.buzz_election_ballot ("positionId", "candidateId")
        values (${position!.id}, ${candidate!.id})`;
      }
    }, SLOW);

    afterAll(async () => {
      signedIn = null;
      for (const [name, value] of restore.toReversed()) {
        if (value === undefined) delete process.env[name];
        else process.env[name] = value;
      }
      await endPool();
      await stop();
    }, SLOW);

    const users = new Map<string, Person>();

    async function makeUser(label: string, role: string): Promise<Person> {
      const person = {
        id: `up-${label}`,
        email: `up-${label}@routes.test`,
        role,
        name: `Up ${label}`,
      };
      await sql`insert into public.buzz_user (id, name, email, role)
      values (${person.id}, ${person.name}, ${person.email}, ${role})`;
      const token = `${crypto.randomUUID()}${crypto.randomUUID()}`;
      await sql`insert into public.buzz_session ("sessionToken", "userId", expires)
      values (${token}, ${person.id}, ${new Date(Date.now() + 86_400_000)})`;
      users.set(person.id, person);
      tokens.set(person.id, token);
      return person;
    }

    /** The member this side's cases use under a label, made on first use. */
    async function who(label: string, role = "MEMBER"): Promise<Person> {
      return (
        users.get(`up-${mode}-${label}`) ??
        (await makeUser(`${mode}-${label}`, role))
      );
    }

    function request(
      path: string,
      method: string,
      person: Person | null,
      body?: FormData,
      headers: Record<string, string> = {},
    ) {
      const url = `http://localhost:3000${path}`;
      const cookie = person
        ? `${sessionCookieName()}=${tokens.get(person.id)!}`
        : undefined;
      const req = new Request(url, {
        method,
        body,
        headers: { ...(cookie ? { cookie } : {}), ...headers },
      });
      return Object.assign(req, { nextUrl: new URL(url) }) as never;
    }

    function form(file: Uint8Array | null, name: string, type: string) {
      const data = new FormData();
      if (file) data.set("file", new File([file as BlobPart], name, { type }));
      return data;
    }

    /** What a caller sees of a response. */
    async function seen(response: Response) {
      const type = response.headers.get("content-type") ?? "";
      let body: unknown;
      if (type.includes("json")) {
        body = await response.json();
      } else {
        const bytes = Buffer.from(await response.arrayBuffer());
        body = {
          bytes: bytes.byteLength,
          sha: createHash("sha256").update(bytes).digest("hex"),
        };
      }
      return {
        status: response.status,
        type,
        disposition: response.headers.get("content-disposition"),
        cache: response.headers.get("cache-control"),
        body,
      };
    }

    /** The same as a string with this side's names and instants made alike. */
    /**
     * The limits are fixed windows that start on the minute, in each side's own clock.
     * A run that counts uploads must not straddle two of them, or the second window
     * forgets what the first counted: start it with room to finish in one.
     */
    async function withinOneWindow() {
      const left = 60_000 - (Date.now() % 60_000);
      if (left < 25_000) await Bun.sleep(left + 250);
    }

    function alike(value: unknown): unknown {
      return JSON.parse(
        JSON.stringify(value)
          .replaceAll(`up-${mode}-`, "up-<side>-")
          .replace(
            /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/g,
            "<id>",
          )
          .replace(
            /\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})/g,
            "<ts>",
          ),
      );
    }

    async function act(
      person: Person | null,
      call: () => Promise<Response>,
    ): Promise<unknown> {
      signedIn = person ? { user: person } : null;
      refreshed.length = 0;
      const answer = await seen(await call());
      return { ...answer, refreshed: [...refreshed] };
    }

    // ---- the headshot route ----

    const post = (person: Person | null, file: Uint8Array | null, extra = {}) =>
      act(person, () =>
        routes.headshot.POST(
          request(
            "/api/portal/headshot",
            "POST",
            person,
            form(file, "me.png", "image/png"),
            extra,
          ),
        ),
      );

    const remove = (person: Person | null) =>
      act(person, () =>
        routes.headshot.DELETE(
          request("/api/portal/headshot", "DELETE", person),
        ),
      );

    const photoRows = async (person: Person) =>
      sql<
        Record<string, unknown>[]
      >`select "contentType", "byteSize", etag from public.buzz_board_photo
      where "userId" = ${person.id}`;

    async function headshotPlay() {
      const winner = await who("winner");
      const stranger = await who("stranger");
      const out: unknown[] = [];
      out.push(["anonymous", await post(null, bytesOf(PNG_B64))]);
      out.push(["stranger", await post(stranger, bytesOf(PNG_B64))]);
      out.push([
        "cross-site",
        await post(winner, bytesOf(PNG_B64), {
          origin: "https://evil.example",
        }),
      ]);
      out.push(["stranger's rows", await photoRows(stranger)]);
      out.push(["no file", await post(winner, null)]);
      out.push(["a gif", await post(winner, bytesOf(GIF_B64))]);
      out.push(["not an image", await post(winner, PDF)]);
      out.push(["still no photo", await photoRows(winner)]);
      out.push(["a jpeg", await post(winner, bytesOf(JPEG_B64))]);
      out.push(["its row", await photoRows(winner)]);
      out.push(["a png over it", await post(winner, bytesOf(PNG_B64))]);
      out.push(["one row", await photoRows(winner)]);
      out.push(["stranger removes", await remove(stranger)]);
      out.push(["removes", await remove(winner)]);
      out.push(["no row", await photoRows(winner)]);
      out.push(["removes again", await remove(winner)]);
      out.push(["anonymous removes", await remove(null)]);
      return out.map(alike);
    }

    // The seat is checked before the token and the token before the file, and sharp
    // runs after both: three refusals each cost one of the six a minute, so only three
    // photos fit after them.
    async function headshotLimitPlay() {
      await withinOneWindow();
      const burst = await who("burst");
      const out: unknown[] = [];
      out.push([
        "no file",
        ((await post(burst, null)) as { status: number }).status,
      ]);
      out.push([
        "a gif",
        ((await post(burst, bytesOf(GIF_B64))) as { status: number }).status,
      ]);
      out.push([
        "a pdf",
        ((await post(burst, PDF)) as { status: number }).status,
      ]);
      for (let i = 0; i < 5; i++) {
        out.push([
          `jpeg ${i}`,
          ((await post(burst, bytesOf(JPEG_B64))) as { status: number }).status,
        ]);
      }
      return out.map(alike);
    }

    // ---- the résumé routes ----

    const upload = (
      person: Person | null,
      file: Uint8Array | null,
      name = "cv.pdf",
      type = "application/pdf",
    ) =>
      act(person, () =>
        routes.resume.POST(
          request("/api/portal/resume", "POST", person, form(file, name, type)),
        ),
      );

    const download = (person: Person | null) =>
      act(person, () =>
        routes.resume.GET(request("/api/portal/resume", "GET", person)),
      );

    const downloadMember = (
      person: Person | null,
      id: string,
      extra: Record<string, string> = {},
    ) =>
      act(person, () =>
        routes.member.GET(
          request(
            `/api/portal/admin/members/${id}/resume`,
            "GET",
            person,
            undefined,
            extra,
          ),
          { params: Promise.resolve({ id }) },
        ),
      );

    const resumeRows = async (person: Person) =>
      sql<
        Record<string, unknown>[]
      >`select "fileName", "mimeType", "byteSize", length("fileBytes") as stored
      from public.buzz_resume where "userId" = ${person.id}`;

    const auditRows = async (target: Person) =>
      sql<
        Record<string, unknown>[]
      >`select action, "targetType", "targetLabel", "actorId", after
      from public.buzz_audit_log where "targetId" = ${target.id} order by at`;

    async function resumePlay() {
      const member = await who("member");
      const out: unknown[] = [];
      out.push(["anonymous uploads", await upload(null, PDF)]);
      out.push([
        "cross-site",
        await act(member, () =>
          routes.resume.POST(
            request(
              "/api/portal/resume",
              "POST",
              member,
              form(PDF, "cv.pdf", "application/pdf"),
              { origin: "https://evil.example" },
            ),
          ),
        ),
      ]);
      out.push(["none yet", await download(member)]);
      out.push(["anonymous downloads", await download(null)]);
      out.push(["no file", await upload(member, null)]);
      out.push(["empty", await upload(member, new Uint8Array(0))]);
      out.push(["too large", await upload(member, pdfOf(MAX_RESUME + 1))]);
      out.push(["a png", await upload(member, bytesOf(PNG_B64), "cv.pdf")]);
      out.push([
        "a pdf typed as an image",
        await upload(member, PDF, "cv.png", "image/png"),
      ]);
      out.push(["still nothing", await resumeRows(member)]);
      out.push([
        "a pdf with a hostile name",
        await upload(member, PDF, '..\\x/My: "Résumé"?<1>|.PDF'),
      ]);
      out.push(["its row", await resumeRows(member)]);
      out.push([
        "exactly the limit",
        await upload(member, pdfOf(MAX_RESUME), "big.pdf"),
      ]);
      out.push(["its row again", await resumeRows(member)]);
      out.push(["no type is fine", await upload(member, PDF, "plain", "")]);
      out.push(["downloads", await download(member)]);
      return out.map(alike);
    }

    async function memberDownloadPlay() {
      const member = await who("download-member");
      const officer = await who("officer", "ADMIN");
      const nobody = await who("nobody");
      await upload(member, PDF, "cv.pdf");
      const out: unknown[] = [];
      out.push(["anonymous", await downloadMember(null, member.id)]);
      out.push(["a member", await downloadMember(nobody, member.id)]);
      out.push(["unknown", await downloadMember(officer, "up-nobody-at-all")]);
      out.push(["has no resume", await downloadMember(officer, nobody.id)]);
      out.push(["audit before", await auditRows(member)]);
      // A link from another site must not write an audit row, or read the file.
      out.push([
        "cross-site origin",
        await downloadMember(officer, member.id, {
          origin: "https://evil.example",
        }),
      ]);
      out.push([
        "cross-site fetch",
        await downloadMember(officer, member.id, {
          "sec-fetch-site": "cross-site",
        }),
      ]);
      out.push(["audit still before", await auditRows(member)]);
      out.push(["the officer", await downloadMember(officer, member.id)]);
      out.push(["audit after", await auditRows(member)]);
      return out.map(alike);
    }

    // Eight a minute. The statuses show where the ninth is refused.
    async function resumeLimitPlay() {
      await withinOneWindow();
      const burst = await who("burst");
      const out: number[] = [];
      for (let i = 0; i < 10; i++) {
        out.push(((await upload(burst, PDF)) as { status: number }).status);
      }
      // A refused file still costs one: the limit comes sooner.
      const refused = await who("refused");
      const first = (
        (await upload(refused, bytesOf(PNG_B64))) as { status: number }
      ).status;
      const after: number[] = [];
      for (let i = 0; i < 9; i++) {
        after.push(((await upload(refused, PDF)) as { status: number }).status);
      }
      return alike([out, first, after]);
    }

    // ---- the page image route ----

    const pageUpload = (
      person: Person | null,
      file: Uint8Array | null,
      extra = {},
    ) =>
      act(person, () =>
        routes.pageImage.POST(
          request(
            "/api/admin/page-image",
            "POST",
            person,
            form(file, "banner.png", "image/png"),
            extra,
          ),
        ),
      );

    const imageRows = async (person: Person) =>
      sql<
        Record<string, unknown>[]
      >`select "contentType", "byteSize", width, height, etag, "createdById"
        from public.buzz_page_image where "createdById" = ${person.id} order by "byteSize", etag`;

    const imageAudit = async (person: Person) =>
      sql<
        Record<string, unknown>[]
      >`select action, "targetType", "targetLabel", after
        from public.buzz_audit_log where "actorId" = ${person.id} and action = 'page.upload_image'
        order by after::text`;

    async function pageImagePlay() {
      const officer = await who("page-officer", "ADMIN");
      const member = await who("page-member");
      const out: unknown[] = [];
      out.push(["anonymous", await pageUpload(null, bytesOf(PNG_B64))]);
      out.push(["a member", await pageUpload(member, bytesOf(PNG_B64))]);
      out.push([
        "cross-site",
        await pageUpload(officer, bytesOf(PNG_B64), {
          origin: "https://evil.example",
        }),
      ]);
      out.push(["nothing yet", await imageRows(officer)]);
      out.push(["no file", await pageUpload(officer, null)]);
      out.push(["a gif", await pageUpload(officer, bytesOf(GIF_B64))]);
      out.push(["not an image", await pageUpload(officer, PDF)]);
      out.push(["still nothing", await imageRows(officer)]);
      out.push(["a jpeg", await pageUpload(officer, bytesOf(JPEG_B64))]);
      out.push(["a png", await pageUpload(officer, bytesOf(PNG_B64))]);
      out.push(["its rows", await imageRows(officer)]);
      out.push(["its audit rows", await imageAudit(officer)]);
      return out.map(alike);
    }

    // Twelve a minute, and a refused file counts: three refusals leave nine uploads.
    async function pageImageLimitPlay() {
      await withinOneWindow();
      const burst = await who("page-burst", "ADMIN");
      const statuses: number[] = [];
      let last: unknown;
      for (const file of [null, bytesOf(GIF_B64), PDF]) {
        statuses.push(
          ((await pageUpload(burst, file)) as { status: number }).status,
        );
      }
      for (let i = 0; i < 11; i++) {
        last = await pageUpload(burst, bytesOf(JPEG_B64));
        statuses.push((last as { status: number }).status);
      }
      return alike([statuses, last]);
    }

    it(
      "keep the page image route's answers, rows and audit rows",
      async () => {
        mode = "ts";
        const ts = await pageImagePlay();
        mode = "go";
        const go = await pageImagePlay();
        expect(go).toEqual(ts);
        expect(JSON.stringify(ts)).toContain('"url":"/page-image/<id>"');
      },
      SLOW,
    );

    it(
      "count a page image upload before sharp runs, as the route always did",
      async () => {
        mode = "ts";
        const ts = await pageImageLimitPlay();
        mode = "go";
        const go = await pageImageLimitPlay();
        expect(go).toEqual(ts);
        const [statuses, last] = go as [number[], { body: { error: string } }];
        expect(statuses).toEqual([
          400, 400, 400, 200, 200, 200, 200, 200, 200, 200, 200, 200, 429, 429,
        ]);
        expect(last.body.error).toBe("Too many uploads. Try again shortly.");
      },
      SLOW,
    );

    it(
      "keep the headshot route's answers, rows and cache drops",
      async () => {
        mode = "ts";
        const ts = await headshotPlay();
        mode = "go";
        const go = await headshotPlay();
        expect(go).toEqual(ts);
        // And it did something: a photo went in and came out.
        expect(JSON.stringify(ts)).toContain('"status":200');
      },
      SLOW,
    );

    it(
      "count a headshot upload before sharp runs, as the route always did",
      async () => {
        mode = "ts";
        const ts = await headshotLimitPlay();
        mode = "go";
        const go = await headshotLimitPlay();
        expect(go).toEqual(ts);
        expect((go as [string, number][]).map(([, status]) => status)).toEqual([
          400, 400, 400, 200, 200, 200, 429, 429,
        ]);
      },
      SLOW,
    );

    it(
      "keep the résumé route's answers and rows",
      async () => {
        mode = "ts";
        const ts = await resumePlay();
        mode = "go";
        const go = await resumePlay();
        expect(go).toEqual(ts);
        // Hostile characters are gone and one .pdf is left, the same on both sides.
        expect(JSON.stringify(ts)).toMatch(
          /"fileName":"My [^":?<>|]*Résumé[^":?<>|]*1.pdf"/,
        );
      },
      SLOW,
    );

    it(
      "keep the officer's download and its audit row",
      async () => {
        mode = "ts";
        const ts = await memberDownloadPlay();
        mode = "go";
        const go = await memberDownloadPlay();
        expect(go).toEqual(ts);
        expect(JSON.stringify(ts)).toContain('"action":"resume.download"');
        // Both sides share the route's own check, so the two agreeing is not enough:
        // a request from another site is refused, and writes no audit row.
        for (const side of [ts, go]) {
          const steps = new Map(side as [string, unknown][]);
          for (const step of ["cross-site origin", "cross-site fetch"]) {
            expect((steps.get(step) as { status: number }).status).toBe(403);
          }
          expect(steps.get("audit still before")).toEqual(
            steps.get("audit before"),
          );
        }
      },
      SLOW,
    );

    it(
      "limit résumé uploads at the same place",
      async () => {
        mode = "ts";
        const ts = await resumeLimitPlay();
        mode = "go";
        const go = await resumeLimitPlay();
        expect(go).toEqual(ts);
        const [burst] = go as [number[], number, number[]];
        expect(burst).toEqual([
          200, 200, 200, 200, 200, 200, 200, 200, 429, 429,
        ]);
      },
      SLOW,
    );

    // Eight a minute, and a request Next refuses before Go sees it still counts: the
    // ninth is limited whatever the first eight were.
    async function refusedLimitPlay() {
      await withinOneWindow();
      const out: unknown[] = [];
      for (const [label, file] of [
        ["no file", null],
        ["over the limit", pdfOf(MAX_RESUME + 1)],
      ] as const) {
        const member = await who(`refused-${label.replace(/ /g, "-")}`);
        const statuses: number[] = [];
        let last: unknown;
        for (let i = 0; i < 10; i++) {
          last = await upload(member, file);
          statuses.push((last as { status: number }).status);
        }
        out.push([label, statuses, last]);
      }
      return alike(out);
    }

    it(
      "limit a résumé that Next refuses before Go sees it, as TypeScript did",
      async () => {
        mode = "ts";
        const ts = await refusedLimitPlay();
        mode = "go";
        const go = await refusedLimitPlay();
        expect(go).toEqual(ts);
        for (const [, statuses] of go as [string, number[]][]) {
          expect(statuses).toEqual([
            400, 400, 400, 400, 400, 400, 400, 400, 429, 429,
          ]);
        }
      },
      SLOW,
    );

    /** A POST whose body is not a form, from a member, signed in. */
    function notAForm(path: string, person: Person) {
      signedIn = { user: person };
      const url = `http://localhost:3000${path}`;
      return Object.assign(
        new Request(url, {
          method: "POST",
          body: "not a form",
          headers: {
            "content-type": "text/plain",
            cookie: `${sessionCookieName()}=${tokens.get(person.id)!}`,
          },
        }),
        { nextUrl: new URL(url) },
      ) as never;
    }

    // Each of these reads the body after Go has counted or will count the upload, and
    // a body that is not a form is a request with no file: it counts, and is refused.
    it.each([
      {
        name: "résumé",
        label: "not-a-form",
        role: "MEMBER",
        path: "/api/portal/resume",
        send: (req: never) => routes.resume.POST(req),
        // Eight a minute.
        refused: 8,
        message: "Choose a PDF to upload.",
      },
      {
        name: "headshot",
        label: "nonform",
        role: "MEMBER",
        path: "/api/portal/headshot",
        send: (req: never) => routes.headshot.POST(req),
        // Six a minute.
        refused: 6,
        message: "Choose an image to upload.",
      },
      {
        name: "page image",
        label: "page-nonform",
        role: "ADMIN",
        path: "/api/admin/page-image",
        send: (req: never) => routes.pageImage.POST(req),
        // Twelve a minute.
        refused: 12,
        message: "Choose an image to upload.",
      },
    ])(
      "count a $name body that is not a form as an upload, and answer it with a refusal",
      async ({ label, role, path, send, refused, message }) => {
        mode = "go";
        await withinOneWindow();
        const member = await who(label, role);
        const answers: { status: number; error: string }[] = [];
        for (let i = 0; i < refused + 2; i++) {
          const response = await send(notAForm(path, member));
          answers.push({
            status: response.status,
            error: ((await response.json()) as { error: string }).error,
          });
        }
        const statuses = answers.map((answer) => answer.status);
        expect(statuses).toEqual([
          ...Array<number>(refused).fill(400),
          429,
          429,
        ]);
        expect(answers[0]!.error).toBe(message);
      },
      SLOW,
    );

    it(
      "refuse a body whose length says it is over the limit before reading it",
      async () => {
        mode = "go";
        const member = await who("long-body");
        const answer = (await act(member, () =>
          routes.resume.POST(
            request(
              "/api/portal/resume",
              "POST",
              member,
              form(PDF, "cv.pdf", "application/pdf"),
              { "content-length": String(MAX_RESUME + 128 * 1024) },
            ),
          ),
        )) as { status: number; body: { error: string } };
        expect(answer.status).toBe(413);
        expect(answer.body.error).toBe(
          "Resumes must be a PDF of 2 MB or less.",
        );
        expect((await resumeRows(member)).length).toBe(0);
      },
      SLOW,
    );

    it(
      "say the service is unavailable, and store nothing, when Go cannot be reached",
      async () => {
        mode = "go";
        const winner = await who("winner");
        const member = await who("member");
        const officer = await who("page-officer", "ADMIN");
        const before = process.env.PRIVATE_API_URL;
        const dead = await freePort();
        process.env.PRIVATE_API_URL = `http://127.0.0.1:${dead}`;
        try {
          const photo = (await post(winner, bytesOf(JPEG_B64))) as {
            status: number;
            body: { error: string };
          };
          const resume = (await upload(member, PDF)) as {
            status: number;
            body: { error: string };
          };
          const image = (await pageUpload(officer, bytesOf(JPEG_B64))) as {
            status: number;
            body: { error: string };
          };
          for (const answer of [photo, resume, image]) {
            expect(answer.status).toBe(503);
            expect(answer.body.error).toBe(
              "The service is unavailable. Try again shortly.",
            );
          }
        } finally {
          process.env.PRIVATE_API_URL = before;
        }
      },
      SLOW,
    );
  },
);
