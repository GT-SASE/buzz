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

const afters: (() => unknown)[] = [];
mock.module("next/server", () => ({
  after: (task: () => unknown) => afters.push(task),
}));

const route = await import("../../sites/web/src/app/api/rpc/[...path]/route");

const SECRET = "s".repeat(40);
const ORIGIN = "https://buzz.test";
const BANNER = {
  params: Promise.resolve({ path: ["buzz.v1.AnnouncementService", "Get"] }),
};

type Req = Parameters<typeof route.POST>[0];

/** What Next hands the route: a Request that also knows its own origin. */
function request(headers: Record<string, string> = {}): Req {
  return Object.assign(
    new Request(`${ORIGIN}/api/rpc/buzz.v1.AnnouncementService/Get`, {
      method: "POST",
      body: "{}",
      headers: { "content-type": "application/json", ...headers },
    }),
    { nextUrl: new URL(ORIGIN) },
  ) as unknown as Req;
}

let fetched: { url: string; headers: Record<string, string> }[];
beforeEach(() => {
  afters.length = 0;
  fetched = [];
  stubEnv("PRIVATE_API_URL", "http://backend.internal:8080");
  stubEnv("BACKEND_INTERNAL_SECRET", SECRET);
  spyOn(globalThis, "fetch").mockImplementation(((
    url: string,
    init: { headers: Record<string, string> },
  ) => {
    fetched.push({ url, headers: init.headers });
    return Promise.resolve(
      new Response("{}", {
        headers: {
          "content-type": "application/json",
          "x-buzz-drain": "election",
        },
      }),
    );
  }) as unknown as typeof fetch);
});
afterEach(() => {
  unstubAllEnvs();
  spyOn(globalThis, "fetch").mockRestore();
});

describe("/api/rpc", () => {
  it("serves POST and nothing else", () => {
    expect(Object.keys(route).filter((key) => /^[A-Z]+$/.test(key))).toEqual([
      "POST",
    ]);
    expect(route.maxDuration).toBe(60);
  });

  it.each([
    [
      "a request from another site",
      { "sec-fetch-site": "cross-site", origin: "https://evil.test" },
    ],
    [
      "a browser that names another origin and no fetch site",
      { origin: "https://evil.test" },
    ],
    [
      "a browser that sends a fetch site and no origin",
      { "sec-fetch-site": "same-site" },
    ],
  ])("refuses %s before it asks Go anything", async (_, headers) => {
    const response = await route.POST(request(headers), BANNER);
    expect(response.status).toBe(403);
    expect(fetched).toEqual([]);
    expect(afters).toEqual([]);
  });

  it.each([
    ["the same origin", { "sec-fetch-site": "same-origin", origin: ORIGIN }],
    ["an address typed into the bar", { "sec-fetch-site": "none" }],
  ])("forwards a call from %s", async (_, headers) => {
    const response = await route.POST(request(headers), BANNER);
    expect(response.status).toBe(200);
    expect(fetched.map(({ url }) => url)).toEqual([
      "http://backend.internal:8080/rpc/buzz.v1.AnnouncementService/Get",
    ]);
  });

  it("answers 404 for a path outside the contract", async () => {
    const response = await route.POST(
      request({ "sec-fetch-site": "same-origin" }),
      {
        params: Promise.resolve({ path: ["..", "internal", "election"] }),
      },
    );
    expect(response.status).toBe(404);
    expect(fetched).toEqual([]);
  });

  it("answers 404 for a method no browser may call, or one the service does not have", async () => {
    const same = { "sec-fetch-site": "same-origin" };
    for (const path of [
      // Only the upload routes call these: they check the file first.
      ["buzz.v1.ResumeService", "Upload"],
      ["buzz.v1.HeadshotService", "ReserveUpload"],
      ["buzz.v1.AnnouncementService", "Nope"],
      ["buzz.v1.AuthService", "Whoami"],
    ]) {
      const response = await route.POST(request(same), {
        params: Promise.resolve({ path }),
      });
      expect(response.status, path.join("/")).toBe(404);
    }
    expect(fetched).toEqual([]);
  });

  it("answers 503 when the address is not http or https", async () => {
    stubEnv("PRIVATE_API_URL", "ftp://backend.internal");
    const response = await route.POST(
      request({ "sec-fetch-site": "same-origin" }),
      BANNER,
    );
    expect(response.status).toBe(503);
    expect(fetched).toEqual([]);
  });

  it("drains the election announcements after it has answered, over the internal route with the secret only", async () => {
    await route.POST(
      request({
        "sec-fetch-site": "same-origin",
        cookie: "authjs.session-token=tok",
      }),
      BANNER,
    );
    expect(afters).toHaveLength(1);
    expect(fetched).toHaveLength(1);

    await afters[0]?.();
    expect(fetched[1]).toEqual({
      url: "http://backend.internal:8080/internal/election/announcements/drain",
      headers: { "x-buzz-internal": SECRET },
    });
  });
});
