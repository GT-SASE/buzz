/**
 * The member's home is dynamic and never cached, and it reads the recruiting
 * notice from the same loader the public pages use. That loader throws on a
 * database error (tests/web/public-loader-errors.test.ts) so a prerendered page
 * keeps its last good copy. Here nothing is stored, so the home swallows the
 * throw: one blip in that read must not become a 500 for every signed-in member.
 */
import { renderToReadableStream } from "react-dom/server";
import {
  afterAll,
  afterEach,
  beforeAll,
  beforeEach,
  describe,
  expect,
  it,
  mock,
  spyOn,
} from "bun:test";

import { stubEnv, unstubAllEnvs } from "../helpers/env";

mock.module("server-only", () => ({}));
// A loader's data cache would answer a later test from an earlier one.
mock.module("next/cache", () => ({
  unstable_cache:
    <A extends unknown[], R>(fn: (...args: A) => R) =>
    (...args: A) =>
      fn(...args),
}));
mock.module("~/app/portal/_lib/session", () => ({
  requireSession: () =>
    Promise.resolve({
      user: { name: "Ada Lovelace", email: "ada@gatech.edu" },
    }),
}));
mock.module("next/headers", () => ({
  headers: () =>
    Promise.resolve(new Headers({ cookie: "authjs.session-token=tok" })),
}));
mock.module("next/server", () => ({ after: () => undefined }));
// Sign-out reaches next-auth; the home only mounts the button.
mock.module("~/app/portal/_components/portal-ui", () => ({
  SignOutButton: () => <button type="button">Sign out</button>,
}));

const BLIP = "connect ECONNREFUSED 127.0.0.1:5432";
const query = mock(async (..._args: unknown[]): Promise<unknown> => {
  throw new Error(BLIP);
});
mock.module("@buzz/auth/db", () => ({ pool: { query }, db: {} }));

const { default: PortalHome } =
  await import("../../sites/web/src/app/portal/(member)/page");

const DAY = 24 * 60 * 60 * 1000;
const iso = (offset: number) => new Date(Date.now() + offset).toISOString();

/** What Go answers, as protobuf JSON: the shape the transport parses. */
const answers: Record<string, unknown> = {
  "buzz.v1.EventService/Home": {
    stats: {
      totalEvents: 3,
      totalPoints: 30,
      memberSince: "2025-09-01T12:00:00Z",
      semester: { totalPoints: 10, totalEvents: 1 },
    },
    attended: [
      {
        id: "a1",
        title: "Spring GBM",
        startsAt: "2026-03-12T22:30:00Z",
        pointsEarned: 10,
        method: "EVENT_CHECK_IN_METHOD_CODE",
      },
    ],
    upcoming: [
      {
        id: "u1",
        title: "Open Mic Night",
        startsAt: iso(-60 * 1000),
        pointsValue: 5,
        checkInOpen: true,
      },
    ],
  },
  "buzz.v1.MemberService/Leaderboard": {
    top: [
      {
        rank: 1,
        name: "Grace Hopper",
        totalPoints: 90,
        totalEvents: 9,
      },
    ],
  },
  "buzz.v1.MentorshipService/Mine": {},
  "buzz.v1.MentorshipService/MyGroup": {},
  "buzz.v1.CommitteeService/Mine": {},
};

/** The recruiting loader's row: a cycle that opened yesterday and closes in three days. */
const openCycle = () => ({
  id: "fall-2026",
  createdAt: new Date(Date.now() - DAY),
  closesAt: new Date(Date.now() + 3 * DAY),
  committees: ["events", "marketing"],
});

/**
 * The page as the member's browser would get it once every read has settled,
 * and what React gave up on. A render that throws inside the page's Suspense
 * leaves the loading skeleton in the HTML and the error here, so the tests read
 * both: an absent card in a skeleton would prove nothing.
 */
async function renderHome() {
  const failures: unknown[] = [];
  const stream = await renderToReadableStream(<PortalHome />, {
    onError: (error) => {
      failures.push(error);
    },
  });
  await stream.allReady;
  return { html: await new Response(stream).text(), failures };
}

const savedUrl = process.env.DATABASE_URL;
beforeAll(() => {
  // The loader returns early without a database URL; the pool above is the fake.
  process.env.DATABASE_URL = "postgres://app@db.example.test/buzz";
});
afterAll(() => {
  if (savedUrl === undefined) delete process.env.DATABASE_URL;
  else process.env.DATABASE_URL = savedUrl;
});

let logged: ReturnType<typeof spyOn<Console, "error">>;
beforeEach(() => {
  stubEnv("PRIVATE_API_URL", "http://backend.internal:8080");
  stubEnv("BACKEND_INTERNAL_SECRET", "s".repeat(40));
  spyOn(globalThis, "fetch").mockImplementation(((url: string) => {
    const body = answers[/\/rpc\/(.+)$/.exec(url)?.[1] ?? ""];
    return Promise.resolve(
      new Response(JSON.stringify(body ?? { code: "unimplemented" }), {
        status: body === undefined ? 404 : 200,
        headers: { "content-type": "application/json" },
      }),
    );
  }) as unknown as typeof fetch);
  logged = spyOn(console, "error").mockImplementation(() => undefined);
});
afterEach(() => {
  logged.mockRestore();
  spyOn(globalThis, "fetch").mockRestore();
  unstubAllEnvs();
  query.mockReset();
});

describe("the member's home while the recruiting read fails", () => {
  beforeEach(() => {
    query.mockImplementation(async () => {
      throw new Error(BLIP);
    });
  });

  it("still renders the home, not an error", async () => {
    const { html, failures } = await renderHome();

    expect(failures).toEqual([]);
    expect(html).toContain("Ada Lovelace");
  });

  it("has no recruiting card, and keeps the events and the standings", async () => {
    const { html } = await renderHome();

    expect(html).not.toContain("Apply to");
    expect(html).not.toContain('href="/portal/committees"');
    expect(html).toContain("Spring GBM");
    expect(html).toContain("Open Mic Night");
    expect(html).toContain("Grace Hopper");
    expect(html).toContain('href="/portal/events"');
    expect(html).toContain('href="/portal/mentorship"');
    expect(html).toContain('href="/portal/elections"');
    expect(html).toContain('href="/portal/resume"');
    expect(html).toContain('href="/portal/settings"');
  });

  it("logs the failure once, under the recruiting event", async () => {
    await renderHome();

    expect(logged).toHaveBeenCalledTimes(1);
    expect(JSON.parse(String(logged.mock.calls[0]![0]))).toEqual({
      level: "error",
      event: "committee.recruiting",
      message: BLIP,
    });
  });
});

describe("the member's home while a cycle is open", () => {
  beforeEach(() => {
    query.mockImplementation(async () => ({ rows: [openCycle()] }));
  });

  it("shows the recruiting card with the committees on offer", async () => {
    const { html, failures } = await renderHome();

    expect(failures).toEqual([]);
    expect(html).toContain("Ada Lovelace");
    expect(html).toMatch(/Apply to Events or Marketing\. Closes /);
    expect(html).toContain('href="/portal/committees"');
  });

  it("logs nothing", async () => {
    await renderHome();

    expect(logged).not.toHaveBeenCalled();
  });

  it("puts an open check-in above the member's card", async () => {
    const { html } = await renderHome();

    expect(html.indexOf("Open Mic Night")).toBeGreaterThan(-1);
    expect(html.indexOf('href="/portal/check-in"')).toBeLessThan(
      html.indexOf("Hello, my name is"),
    );
  });
});

describe("the member's home after checking in", () => {
  const home = "buzz.v1.EventService/Home";
  const usual = answers[home] as Record<string, unknown>;
  afterEach(() => {
    answers[home] = usual;
  });
  beforeEach(() => {
    query.mockImplementation(async () => ({ rows: [] }));
  });

  const openEvent = (id: string, attended: boolean) => ({
    id,
    title: `Event ${id}`,
    startsAt: iso(-60 * 1000),
    pointsValue: 5,
    checkInOpen: true,
    ...(attended ? { attendedAt: iso(-30 * 1000) } : {}),
  });

  async function checkInLeads(upcoming: object[]) {
    answers[home] = { ...usual, upcoming };
    const { html, failures } = await renderHome();
    expect(failures).toEqual([]);
    expect(html).toContain("Hello, my name is");
    return (
      html.indexOf('href="/portal/check-in"') <
      html.indexOf("Hello, my name is")
    );
  }

  it("puts the card first once every open event is checked in to", async () => {
    expect(await checkInLeads([openEvent("u1", true)])).toBe(false);
  });

  it("keeps check-in first while one of two open events is left", async () => {
    expect(
      await checkInLeads([openEvent("u1", true), openEvent("u2", false)]),
    ).toBe(true);
  });
});
