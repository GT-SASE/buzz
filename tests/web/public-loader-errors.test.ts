/**
 * A database blip while Next renders a public page must not replace the last
 * good page with a cached 404, an empty calendar, a board that lost its names
 * or a sitemap without pages. The loaders rethrow, so Next drops the failed
 * render and keeps the old copy (see `lib/render-load.ts`); only `next build`,
 * which has no old copy, renders a fallback.
 */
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

mock.module("server-only", () => ({}));
// A loader's data cache would answer a later test from an earlier one.
mock.module("next/cache", () => ({
  unstable_cache:
    <A extends unknown[], R>(fn: (...args: A) => R) =>
    (...args: A) =>
      fn(...args),
}));

const BLIP = "connect ECONNREFUSED 127.0.0.1:5432";
const query = mock(async (..._args: unknown[]): Promise<unknown> => {
  throw new Error(BLIP);
});
mock.module("@buzz/auth/db", () => ({ pool: { query }, db: {} }));

const { getPublishedPage, getPublishedPageList, getPageRedirect } =
  await import("../../sites/web/src/data/pages");
const { getChapterEvent, getChapterEvents } =
  await import("../../sites/web/src/data/chapter-events");
const { getBoard } = await import("../../sites/web/src/data/board");
const { board: handWritten } = await import("../../sites/web/src/data/content");
const { getAnnouncement } =
  await import("../../sites/web/src/data/announcement");
const { getCommitteeRecruiting } =
  await import("../../sites/web/src/data/committee-recruiting");
const { default: sitemap } = await import("../../sites/web/src/app/sitemap");

const savedUrl = process.env.DATABASE_URL;
const savedPhase = process.env.NEXT_PHASE;

beforeAll(() => {
  // The loaders return early without a database URL; the pool above is the fake.
  process.env.DATABASE_URL = "postgres://app@db.example.test/buzz";
});

afterAll(() => {
  if (savedUrl === undefined) delete process.env.DATABASE_URL;
  else process.env.DATABASE_URL = savedUrl;
});

let logged: string[] = [];

beforeEach(() => {
  delete process.env.NEXT_PHASE;
  query.mockClear();
  logged = [];
  spyOn(console, "error").mockImplementation((line: string) => {
    logged.push(line);
  });
});

afterEach(() => {
  spyOn(console, "error").mockRestore();
  if (savedPhase === undefined) delete process.env.NEXT_PHASE;
  else process.env.NEXT_PHASE = savedPhase;
});

describe("a database error while a public page renders", () => {
  it("is not a not-found for a published page", async () => {
    // Before: both answered null, so the page called notFound() and Next
    // stored that 404 for the revalidate window (tests/web/slug-page.test.tsx).
    await expect(getPublishedPage("spring-recruiting")).rejects.toThrow(BLIP);
    await expect(getPageRedirect("spring-recruiting")).rejects.toThrow(BLIP);
  });

  it("is not an empty calendar", async () => {
    await expect(getChapterEvents()).rejects.toThrow(BLIP);
    await expect(getChapterEvent("an-event")).rejects.toThrow(BLIP);
  });

  it("is not the hand-written board over the elected one", async () => {
    await expect(getBoard()).rejects.toThrow(BLIP);
  });

  it("is not a page without the banner or the recruiting notice", async () => {
    await expect(getAnnouncement()).rejects.toThrow(BLIP);
    await expect(getCommitteeRecruiting()).rejects.toThrow(BLIP);
  });

  it("is not a sitemap without pages and events", async () => {
    await expect(getPublishedPageList()).rejects.toThrow(BLIP);
    await expect(sitemap()).rejects.toThrow(BLIP);
  });

  it("is still null for a slug that really is not there", async () => {
    query.mockImplementation(async () => ({ rows: [] }));
    try {
      expect(await getPublishedPage("no-such-page")).toBeNull();
      expect(await getPageRedirect("no-such-page")).toBeNull();
    } finally {
      query.mockImplementation(async () => {
        throw new Error(BLIP);
      });
    }
  });

  it("serves the hand-written board only when no election is published", async () => {
    query.mockImplementation(async () => ({ rows: [] }));
    try {
      expect(await getBoard()).toBe(handWritten);
    } finally {
      query.mockImplementation(async () => {
        throw new Error(BLIP);
      });
    }
  });
});

describe("a database error during next build", () => {
  beforeEach(() => {
    process.env.NEXT_PHASE = "phase-production-build";
  });

  it("is logged and does not stop the build: each page renders its fallback", async () => {
    expect(await getPublishedPage("spring-recruiting")).toBeNull();
    expect(await getPageRedirect("spring-recruiting")).toBeNull();
    expect(await getPublishedPageList()).toEqual([]);
    expect(await getChapterEvents()).toEqual({ upcoming: [], past: [] });
    expect(await getBoard()).toBe(handWritten);
    expect(await getAnnouncement()).toBeNull();
    expect(await getCommitteeRecruiting()).toBeNull();

    const events = logged.map(
      (line) => (JSON.parse(line) as { event: string }).event,
    );
    expect(events).toEqual([
      "pages.load",
      "pages.redirect",
      "pages.list",
      "chapter.calendar",
      "board.load",
      "announcement.load",
      "committee.recruiting",
    ]);
  });

  it("builds the sitemap from the static routes alone", async () => {
    const entries = await sitemap();
    expect(entries.length).toBeGreaterThan(0);
    expect(entries.some((entry) => entry.url.endsWith("/events"))).toBe(true);
  });

  it("does not hide an error from the single-event page", async () => {
    // generateStaticParams lists no event when the calendar is down, so no
    // event page is built to need this.
    await expect(getChapterEvent("an-event")).rejects.toThrow(BLIP);
  });
});

describe("a database error once the server is running", () => {
  it("is an error whatever else the environment names as the phase", async () => {
    process.env.NEXT_PHASE = "phase-production-server";
    await expect(getChapterEvents()).rejects.toThrow(BLIP);
  });
});
