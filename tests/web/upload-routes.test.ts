/**
 * The routes that take a file (a resume, a board photo, a page image) check who
 * is asking and where from, check the file, and leave every rule and every write
 * to the Go service. Go is a fake here: fetch, answering Connect's JSON, so the
 * generated client runs for real.
 */
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  mock,
  spyOn,
} from "bun:test";

import { stubEnv, unstubAllEnvs } from "../helpers/env";

type Session = { user: { id: string; role: string } } | null;
let session: Session = null;
mock.module("server-only", () => ({}));
mock.module("../../packages/auth/src/index.ts", () => ({
  auth: () => Promise.resolve(session),
  handlers: {},
  signIn: () => Promise.resolve(undefined),
  signOut: () => Promise.resolve(undefined),
}));
mock.module("next/cache", () => ({
  revalidatePath: () => undefined,
  revalidateTag: () => undefined,
  unstable_cache:
    <A extends unknown[], R>(fn: (...args: A) => R) =>
    (...args: A) =>
      fn(...args),
}));
// The board photo and page image routes run sharp, which these tests do not need.
mock.module("../../sites/web/src/lib/headshot.ts", () => ({
  HEADSHOT_MAX_UPLOAD_BYTES: 5 * 1024 * 1024,
  processHeadshot: () =>
    Promise.resolve({ error: "That image could not be read." }),
}));
mock.module("../../sites/web/src/lib/page-image.ts", () => ({
  pageImageUrl: (imageId: string) => `/page-image/${imageId}`,
  processPageImage: () =>
    Promise.resolve({ error: "That image could not be read." }),
}));

const resume = await import("../../sites/web/src/app/api/portal/resume/route");
const headshot =
  await import("../../sites/web/src/app/api/portal/headshot/route");
const pageImage =
  await import("../../sites/web/src/app/api/admin/page-image/route");
const memberResume =
  await import("../../sites/web/src/app/api/portal/admin/members/[id]/resume/route");
const { goFailure } = await import("../../sites/web/src/rpc/upload");
const { RESUME_MAX_BYTES } = await import("../../sites/web/src/lib/resume");

const SECRET = "s".repeat(40);
const ORIGIN = "https://buzz.test";
const SAME = { "sec-fetch-site": "same-origin", origin: ORIGIN };
const MEMBER = { user: { id: "m1", role: "MEMBER" } };
const OFFICER = { user: { id: "o1", role: "ADMIN" } };

type Sent = { path: string; body: unknown; headers: Record<string, string> };
let sent: Sent[];
let goAnswers: (path: string, body: unknown) => Response;

const ok = (body: unknown = {}) => Response.json(body);
const refused = (code: string, message: string, status: number) =>
  Response.json({ code, message }, { status });

/** What Next hands a route: a Request that also knows its own origin. */
function post(
  path: string,
  body: BodyInit | null,
  headers: Record<string, string> = SAME,
) {
  return Object.assign(
    new Request(`${ORIGIN}${path}`, { method: "POST", body, headers }),
    { nextUrl: new URL(ORIGIN) },
  ) as never;
}

const get = (path: string, headers: Record<string, string> = SAME) =>
  Object.assign(new Request(`${ORIGIN}${path}`, { headers }), {
    nextUrl: new URL(ORIGIN),
  }) as never;

/** A form posted to the resume route as a browser sends it: its type and its length. */
async function upload(body: FormData, headers: Record<string, string> = SAME) {
  const encoded = new Response(body);
  const bytes = await encoded.blob();
  return post("/api/portal/resume", bytes, {
    ...headers,
    "content-type": encoded.headers.get("content-type") ?? "",
    "content-length": String(bytes.size),
  });
}

const form = (file?: File) => {
  const data = new FormData();
  if (file) data.set("file", file);
  return data;
};

const pdf = (size = 20) =>
  new File(
    [Buffer.concat([Buffer.from("%PDF-"), Buffer.alloc(size)])],
    "cv.pdf",
    {
      type: "application/pdf",
    },
  );

beforeEach(() => {
  session = MEMBER;
  sent = [];
  goAnswers = () => ok();
  stubEnv("PRIVATE_API_URL", "http://backend.internal:8080");
  stubEnv("BACKEND_INTERNAL_SECRET", SECRET);
  spyOn(globalThis, "fetch").mockImplementation((async (
    input: RequestInfo | URL,
    init?: RequestInit,
  ) => {
    const url = new URL(input instanceof Request ? input.url : String(input));
    const text = init?.body ? await new Response(init.body).text() : "";
    const path = url.pathname.replace(/^\/rpc\/buzz\.v1\./, "");
    const body = text ? (JSON.parse(text) as unknown) : {};
    sent.push({
      path,
      body,
      headers: Object.fromEntries(new Headers(init?.headers).entries()),
    });
    return goAnswers(path, body);
  }) as unknown as typeof fetch);
  spyOn(console, "error").mockImplementation(() => undefined);
});
afterEach(() => {
  unstubAllEnvs();
  spyOn(globalThis, "fetch").mockRestore();
  spyOn(console, "error").mockRestore();
});

const paths = () => sent.map((call) => call.path);

describe("POST /api/portal/resume", () => {
  it("sends the file to Go with the member's session and the internal secret", async () => {
    goAnswers = () =>
      ok({
        fileName: "cv.pdf",
        byteSize: 25,
        uploadedAt: "2026-12-01T10:00:00Z",
      });

    const response = await resume.POST(
      await upload(form(pdf()), {
        ...SAME,
        cookie: "authjs.session-token=tok",
      }),
    );

    expect(response.status).toBe(200);
    expect(await response.json()).toEqual({
      fileName: "cv.pdf",
      byteSize: 25,
      uploadedAt: "2026-12-01T10:00:00.000Z",
    });
    expect(paths()).toEqual(["ResumeService/Upload"]);
    expect(sent[0]?.headers).toMatchObject({
      "x-buzz-internal": SECRET,
      "x-buzz-session": "tok",
    });
    expect(sent[0]?.body).toMatchObject({ fileName: "cv.pdf" });
  });

  it("refuses a request from another site, and a signed-out caller, before Go hears of it", async () => {
    const cross = await resume.POST(
      await upload(form(pdf()), {
        "sec-fetch-site": "cross-site",
        origin: "https://evil.test",
      }),
    );
    expect(cross.status).toBe(403);

    session = null;
    const out = await resume.POST(await upload(form(pdf())));
    expect(out.status).toBe(401);
    expect(sent).toEqual([]);
  });

  it("refuses a request that declares far more than the limit without reading it", async () => {
    const response = await resume.POST(
      post("/api/portal/resume", form(pdf()), {
        ...SAME,
        "content-length": String(RESUME_MAX_BYTES + 64 * 1024 + 1),
      }),
    );
    expect(response.status).toBe(413);
    expect(sent).toEqual([]);
  });

  it("answers 411 when the length is missing, and reads nothing", async () => {
    // A Request built from a form carries no Content-Length, as a chunked body
    // does not: formData() would buffer however much arrives.
    const response = await resume.POST(
      post("/api/portal/resume", form(pdf()), SAME),
    );

    expect(response.status).toBe(411);
    expect(sent).toEqual([]);
  });

  it.each(["", "abc", "-1", "1e3", "+5", "0x10", "9".repeat(16)])(
    "answers 411 when the length is %j",
    async (length) => {
      const response = await resume.POST(
        post("/api/portal/resume", form(pdf()), {
          ...SAME,
          "content-length": length,
        }),
      );

      expect(response.status).toBe(411);
      expect(sent).toEqual([]);
    },
  );

  it.each([
    ["no file", () => form(), "Choose a PDF to upload."],
    [
      "a file over the limit",
      () => form(pdf(RESUME_MAX_BYTES)),
      "Resumes must be a PDF of 2 MB or less.",
    ],
  ])(
    "refuses %s with its own words and never asks Go, so it spends no token",
    async (_label, body, message) => {
      const response = await resume.POST(await upload(body()));

      expect(response.status).toBe(400);
      expect(await response.json()).toEqual({ error: message });
      expect(sent).toEqual([]);
    },
  );

  it("answers 429 for a member who has used up their uploads", async () => {
    goAnswers = () =>
      refused(
        "resource_exhausted",
        "Too many requests. Try again shortly.",
        429,
      );

    const response = await resume.POST(await upload(form(pdf())));

    expect(response.status).toBe(429);
    expect(await response.json()).toEqual({
      error: "Too many requests. Try again shortly.",
    });
    expect(paths()).toEqual(["ResumeService/Upload"]);
  });

  it("passes on Go's sentence for a refused file, and no one else's for a fault", async () => {
    goAnswers = () => refused("invalid_argument", "Upload a PDF.", 400);
    const bad = await resume.POST(await upload(form(pdf())));
    expect(bad.status).toBe(400);
    expect(await bad.json()).toEqual({ error: "Upload a PDF." });

    goAnswers = () =>
      refused("internal", "pq: password for 10.0.0.9 failed", 500);
    const broken = await resume.POST(await upload(form(pdf())));
    expect(broken.status).toBe(500);
    expect(JSON.stringify(await broken.json())).not.toContain("10.0.0.9");
  });

  it("answers 503 when Go cannot be reached or is not configured", async () => {
    goAnswers = () => {
      throw new TypeError("connect ECONNREFUSED 10.0.0.9:8080");
    };
    const down = await resume.POST(await upload(form(pdf())));
    expect(down.status).toBe(503);
    expect(JSON.stringify(await down.json())).not.toContain("10.0.0.9");

    stubEnv("PRIVATE_API_URL", "ftp://backend.internal");
    sent = [];
    const unset = await resume.POST(await upload(form(pdf())));
    expect(unset.status).toBe(503);
    expect(sent).toEqual([]);
  });
});

describe("GET /api/portal/resume", () => {
  it("serves Go's bytes as an attachment that is never cached", async () => {
    goAnswers = () =>
      ok({
        fileName: "cv.pdf",
        data: Buffer.from("%PDF-1").toString("base64"),
      });

    const response = await resume.GET(get("/api/portal/resume"));

    expect(response.status).toBe(200);
    expect(await response.text()).toBe("%PDF-1");
    expect(response.headers.get("content-type")).toBe("application/pdf");
    expect(response.headers.get("cache-control")).toBe("private, no-store");
    expect(response.headers.get("content-disposition")).toContain("cv.pdf");
  });

  it("answers 404 with Go's sentence when there is no resume, and 401 when signed out", async () => {
    goAnswers = () => refused("not_found", "Resume not found.", 404);
    const missing = await resume.GET(get("/api/portal/resume"));
    expect(missing.status).toBe(404);
    expect(await missing.json()).toEqual({ error: "Resume not found." });

    session = null;
    sent = [];
    expect((await resume.GET(get("/api/portal/resume"))).status).toBe(401);
    expect(sent).toEqual([]);
  });
});

describe("GET /api/portal/admin/members/[id]/resume", () => {
  const context = (id: string) => ({ params: Promise.resolve({ id }) });

  it("lets only an officer ask, and from this site", async () => {
    goAnswers = () => ok({ fileName: "a.pdf", data: "" });

    expect((await memberResume.GET(get("/x"), context("m2"))).status).toBe(403);
    session = null;
    expect((await memberResume.GET(get("/x"), context("m2"))).status).toBe(401);
    session = OFFICER;
    expect(
      (
        await memberResume.GET(
          get("/x", {
            "sec-fetch-site": "cross-site",
            origin: "https://evil.test",
          }),
          context("m2"),
        )
      ).status,
    ).toBe(403);
    expect(sent).toEqual([]);

    const served = await memberResume.GET(get("/x"), context("m2"));
    expect(served.status).toBe(200);
    expect(sent[0]).toMatchObject({
      path: "ResumeService/DownloadMember",
      body: { memberId: "m2" },
    });
  });

  it("serves nothing when Go refuses, since Go logs the download before it returns the bytes", async () => {
    session = OFFICER;
    goAnswers = () => refused("internal", "audit failed", 500);

    const response = await memberResume.GET(get("/x"), context("m2"));

    expect(response.status).toBe(500);
    expect(await response.json()).toEqual({ error: "Something went wrong." });
  });
});

describe("/api/portal/headshot", () => {
  it("counts the upload with Go before it looks at the file, so a file sharp refuses still counts", async () => {
    const none = await headshot.POST(post("/api/portal/headshot", form()));
    expect(none.status).toBe(400);
    expect(paths()).toEqual(["HeadshotService/ReserveUpload"]);

    const file = new File([Buffer.from("not an image")], "me.png");
    const refusedImage = await headshot.POST(
      post("/api/portal/headshot", form(file)),
    );
    expect(refusedImage.status).toBe(400);
    expect(await refusedImage.json()).toEqual({
      error: "That image could not be read.",
    });
    expect(paths()).toEqual([
      "HeadshotService/ReserveUpload",
      "HeadshotService/ReserveUpload",
    ]);
  });

  it("passes on Go's refusal for a member with no seat, and 429 for the limit", async () => {
    goAnswers = () =>
      refused(
        "permission_denied",
        "Only members on the current board can add a board photo.",
        403,
      );
    const noSeat = await headshot.POST(post("/api/portal/headshot", form()));
    expect(noSeat.status).toBe(403);
    expect(await noSeat.json()).toEqual({
      error: "Only members on the current board can add a board photo.",
    });

    goAnswers = () => refused("resource_exhausted", "slow down", 429);
    const limited = await headshot.POST(post("/api/portal/headshot", form()));
    expect(limited.status).toBe(429);
    expect(await limited.json()).toEqual({
      error: "Too many requests. Try again shortly.",
    });

    goAnswers = () =>
      refused("unavailable", "Board photos are not ready yet.", 503);
    const notReady = await headshot.POST(post("/api/portal/headshot", form()));
    expect(notReady.status).toBe(503);
    expect(await notReady.json()).toEqual({
      error: "Board photos are not ready yet.",
    });
  });

  it("takes the member's own photo down through Go, and refuses another site and a signed-out caller", async () => {
    const removed = await headshot.DELETE(post("/api/portal/headshot", null));
    expect(removed.status).toBe(200);
    expect(await removed.json()).toEqual({ removed: true });
    expect(paths()).toEqual(["HeadshotService/RemoveMine"]);

    sent = [];
    const cross = await headshot.DELETE(
      post("/api/portal/headshot", null, {
        "sec-fetch-site": "cross-site",
        origin: "https://evil.test",
      }),
    );
    expect(cross.status).toBe(403);
    session = null;
    expect(
      (await headshot.DELETE(post("/api/portal/headshot", null))).status,
    ).toBe(401);
    expect(sent).toEqual([]);
  });
});

describe("POST /api/admin/page-image", () => {
  it("is for an officer on this site, and counts the upload with Go first", async () => {
    session = MEMBER;
    expect((await pageImage.POST(post("/x", form()))).status).toBe(403);
    session = null;
    expect((await pageImage.POST(post("/x", form()))).status).toBe(401);
    session = OFFICER;
    expect(
      (
        await pageImage.POST(
          post("/x", form(), {
            "sec-fetch-site": "cross-site",
            origin: "https://evil.test",
          }),
        )
      ).status,
    ).toBe(403);
    expect(sent).toEqual([]);

    const none = await pageImage.POST(post("/x", form()));
    expect(none.status).toBe(400);
    expect(paths()).toEqual(["PageService/ReserveImageUpload"]);
  });

  it("says the route's own words for the limit", async () => {
    session = OFFICER;
    goAnswers = () => refused("resource_exhausted", "slow down", 429);

    const response = await pageImage.POST(post("/x", form()));

    expect(response.status).toBe(429);
    expect(await response.json()).toEqual({
      error: "Too many uploads. Try again shortly.",
    });
  });
});

describe("goFailure", () => {
  it("never says more than the code for a fault of ours", async () => {
    const { Code, ConnectError } = await import("@connectrpc/connect");
    const messages = { signIn: "Sign in." };
    const secret = goFailure(
      new ConnectError("Internal secret required.", Code.Unauthenticated),
      messages,
    );
    // A refused secret is this deployment's fault, not a member who signed out.
    expect(secret.status).toBe(503);
    expect(goFailure(new Error("boom at 10.0.0.9"), messages).status).toBe(500);
    expect(
      goFailure(new ConnectError("x", Code.Unauthenticated), messages).status,
    ).toBe(401);
    expect(
      goFailure(new ConnectError("x", Code.DeadlineExceeded), messages).status,
    ).toBe(503);
    expect(
      JSON.stringify(
        await goFailure(
          new ConnectError("host 10.0.0.9", Code.Unavailable),
          messages,
        ).json(),
      ),
    ).not.toContain("10.0.0.9");
  });
});
