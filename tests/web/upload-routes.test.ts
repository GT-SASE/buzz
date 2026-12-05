/**
 * The routes that take a file (a board photo, a page image) check who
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

const headshot =
  await import("../../sites/web/src/app/api/portal/headshot/route");
const pageImage =
  await import("../../sites/web/src/app/api/admin/page-image/route");
const { goFailure } = await import("../../sites/web/src/rpc/upload");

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

const form = (file?: File) => {
  const data = new FormData();
  if (file) data.set("file", file);
  return data;
};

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
