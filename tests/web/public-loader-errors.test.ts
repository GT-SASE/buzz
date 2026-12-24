/**
 * A database blip while Next renders a public page must not replace the last
 * good page with a cached 404, an empty calendar, a board that lost its names
 * or a sitemap without pages. The loaders do not catch it: Next drops a render
 * that throws and keeps the old copy.
 */
import {
  afterAll,
  beforeAll,
  beforeEach,
  describe,
  expect,
  it,
  mock,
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
const down = async (): Promise<unknown> => {
  throw new Error(BLIP);
};
const query = mock(down);
mock.module("@buzz/auth/db", () => ({ pool: { query }, db: {} }));

const { getPublishedPage, getPublishedPageList, getPageRedirect } =
  await import("../../sites/web/src/data/pages");
const { getChapterEvent, getChapterEvents, getSchoolYearEvents } =
  await import("../../sites/web/src/data/chapter-events");
const { getBoard } = await import("../../sites/web/src/data/board");
const { board: handWritten } = await import("../../sites/web/src/data/content");
const { getAnnouncement } =
  await import("../../sites/web/src/data/announcement");
const { getCommitteeRecruiting } =
  await import("../../sites/web/src/data/committee-recruiting");
const { default: sitemap } = await import("../../sites/web/src/app/sitemap");

const savedUrl = process.env.DATABASE_URL;

beforeAll(() => {
  // The loaders return early without a database URL; the pool above is the fake.
  process.env.DATABASE_URL = "postgres://app@db.example.test/buzz";
});

afterAll(() => {
  if (savedUrl === undefined) delete process.env.DATABASE_URL;
  else process.env.DATABASE_URL = savedUrl;
});

beforeEach(() => {
  query.mockImplementation(down);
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
    // On its own: the calendar above already stops at its first query.
    await expect(getSchoolYearEvents("2026-2027")).rejects.toThrow(BLIP);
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
});

describe("a database that answers with nothing", () => {
  beforeEach(() => {
    query.mockImplementation(async () => ({ rows: [] }));
  });

  it("is still null for a slug that really is not there", async () => {
    expect(await getPublishedPage("no-such-page")).toBeNull();
    expect(await getPageRedirect("no-such-page")).toBeNull();
  });

  it("serves the hand-written board only when no election is published", async () => {
    expect(await getBoard()).toBe(handWritten);
  });
});
