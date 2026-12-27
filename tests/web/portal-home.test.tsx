/**
 * The member's home is dynamic and never cached, and it reads the recruiting
 * notice from the same loader the public pages use. That loader throws on a
 * database error (tests/web/public-loader-errors.test.ts) so a prerendered page
 * keeps its last good copy. Here nothing is stored, so the home swallows the
 * throw: one blip in that read must not become a 500 for every signed-in member.
 */
import * as React from "react";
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
// React's `cache` memoizes for one server render and passes through anywhere
// else. This stands in for a render, so the home's prefetch and its
// `HydrateClient` share one QueryClient, as they do under Next.
let memo = new Map<unknown, unknown>();
mock.module("react", () => ({
  ...React,
  default: React,
  cache:
    <A extends unknown[], R>(fn: (...args: A) => R) =>
    (...args: A): R => {
      if (!memo.has(fn)) memo.set(fn, fn(...args));
      return memo.get(fn) as R;
    },
}));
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

const BLIP = "connect ECONNREFUSED 127.0.0.1:5432";
const query = mock(async (..._args: unknown[]): Promise<unknown> => {
  throw new Error(BLIP);
});
mock.module("@buzz/auth/db", () => ({ pool: { query }, db: {} }));

const { default: PortalHome } =
  await import("../../sites/web/src/app/portal/(member)/page");
const { HydrateClient } = await import("../../sites/web/src/rpc/hydrate");

/** Every element of a type in a tree no renderer has walked, in page order. */
function findAll(node: React.ReactNode, type: unknown): React.JSX.Element[] {
  if (Array.isArray(node)) {
    return node.flatMap((child) => findAll(child, type));
  }
  if (!React.isValidElement<{ children?: React.ReactNode }>(node)) return [];
  return node.type === type ? [node] : findAll(node.props.children, type);
}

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
  "buzz.v1.EventService/Upcoming": {
    events: [
      {
        id: "u2",
        title: "January GBM",
        startsAt: iso(7 * DAY),
        rsvpOpen: true,
      },
    ],
  },
  "buzz.v1.EventService/PendingFeedback": {
    events: [{ id: "p1", title: "Last GBM", startsAt: iso(-DAY) }],
  },
  "buzz.v1.MemberService/Leaderboard": {
    // Ranked, so the only check-in link on the page is the button itself.
    you: { rank: 4, totalPoints: 30, totalEvents: 3 },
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
  memo = new Map();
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
    expect(html).toContain("January GBM");
    // "All events". The other pages are the navigation's to link.
    expect(html).toContain('href="/portal/events"');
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

  it.each([
    ["COMMITTEE_STATUS_SUBMITTED", false],
    ["COMMITTEE_STATUS_WITHDRAWN", true],
  ])(
    "asks a member with an application at %s to apply: %p",
    async (status, asks) => {
      const mine = "buzz.v1.CommitteeService/Mine";
      const usual = answers[mine];
      answers[mine] = {
        application: { id: "a1", status, submittedAt: iso(-DAY) },
        open: true,
      };
      try {
        const { html, failures } = await renderHome();

        expect(failures).toEqual([]);
        expect(html.includes("Apply to Events or Marketing")).toBe(asks);
        expect(html.includes("Your application")).toBe(!asks);
      } finally {
        answers[mine] = usual;
      }
    },
  );

  it("logs nothing", async () => {
    await renderHome();

    expect(logged).not.toHaveBeenCalled();
  });

  // The other reads hold kin group-mates' emails and the member's application.
  it("puts the upcoming events and pending feedback in the HTML's query state, and nothing else", async () => {
    memo = new Map();
    const body = PortalHome().props.children as React.JSX.Element;
    const tree = await (body.type as () => Promise<React.JSX.Element>)();
    const queries = findAll(tree, HydrateClient).flatMap(
      (boundary) =>
        HydrateClient(boundary.props).props.children.props.state.queries,
    );

    expect(
      queries.map(
        (sent: { queryKey: [string, { methodName: string }] }) =>
          sent.queryKey[1].methodName,
      ),
    ).toEqual(["PendingFeedback", "Upcoming"]);
  });

  it("puts the card, then the check-in, then the feedback card, then the tabs", async () => {
    const { html } = await renderHome();

    const order = [
      "Ada Lovelace",
      "Open Mic Night",
      'href="/portal/check-in"',
      "Rate this event",
      'role="tablist"',
    ].map((mark) => html.indexOf(mark));
    expect(order.every((at) => at > -1)).toBe(true);
    expect(order).toEqual([...order].sort((a, b) => a - b));
  });

  it("shows the KIN band to a member who signed up, and to no one else", async () => {
    expect((await renderHome()).html).not.toContain(
      'href="/portal/mentorship"',
    );

    const mine = "buzz.v1.MentorshipService/Mine";
    const usual = answers[mine];
    answers[mine] = {
      signup: {
        role: "MENTORSHIP_ROLE_MENTEE",
        status: "MENTORSHIP_STATUS_ENROLLED",
        points: 10,
      },
    };
    const { html } = await renderHome();
    answers[mine] = usual;

    expect(html).toContain('href="/portal/mentorship"');
    expect(html).toContain("KIN points");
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

  async function homeWith(upcoming: object[]) {
    answers[home] = { ...usual, upcoming };
    const { html, failures } = await renderHome();
    expect(failures).toEqual([]);
    return {
      // React marks the seam between two text nodes with a comment.
      text: html.replaceAll("<!-- -->", ""),
      button: html.includes('href="/portal/check-in"'),
    };
  }

  it("says Checked in instead of the button once every open event is done", async () => {
    const { text, button } = await homeWith([openEvent("u1", true)]);

    expect(text).toContain("Checked in +5");
    expect(button).toBe(false);
  });

  it("keeps the button while one of two open events is left", async () => {
    const { text, button } = await homeWith([
      openEvent("u1", true),
      openEvent("u2", false),
    ]);

    expect(text).toContain("Event u1");
    expect(text).toContain("Event u2");
    expect(button).toBe(true);
  });

  it("keeps the button, with no event title, when nothing is open", async () => {
    const { text, button } = await homeWith([]);

    expect(button).toBe(true);
    expect(text).not.toContain("Checked in +");
  });
});
