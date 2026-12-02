/**
 * The public pages read the Go backend's tables with plain SQL. This runs each
 * loader against a real Postgres (TEST_DATABASE_URL, migrated by goose: `bun run
 * db:migrate`), so a column or table the SQL names wrongly fails here and not on
 * the site. It seeds rows with ids and slugs of its own and removes them after.
 */
import { afterAll, beforeAll, describe, expect, it, mock } from "bun:test";

import type * as Db from "../../packages/auth/src/db";

mock.module("server-only", () => ({}));
// A loader's cache would answer the second test from the first; run them bare.
mock.module("next/cache", () => ({
  unstable_cache:
    <A extends unknown[], R>(fn: (...args: A) => R) =>
    (...args: A) =>
      fn(...args),
}));

const enabled = Boolean(process.env.DATABASE_URL);

const run = `p34${Math.random().toString(36).slice(2, 8)}`;
const id = (name: string) => `${run}-${name}`;

describe.skipIf(!enabled)("the public loaders on a real database", () => {
  let pool: typeof Db.pool;

  const users = [id("officer"), id("winner"), id("runner-up")];
  const pageSlugs = [id("page"), id("draft"), id("renamed"), "site-banner"];
  const eventIds = [id("event-live"), id("event-archived"), id("event-old")];
  const cycleId = "fall-2026";
  const electionId = id("election");

  beforeAll(async () => {
    ({ pool } = await import("../../packages/auth/src/db"));
    await cleanup();

    for (const [i, user] of users.entries()) {
      await pool.query(
        `insert into buzz_user (id, email, name) values ($1, $2, $3)`,
        [user, `${user}@example.test`, i === 1 ? "Winner" : `Member ${i}`],
      );
    }

    await pool.query(
      `insert into buzz_page (id, slug, title, description, body, published)
       values ($1, $2, 'Live page', 'About it', 'Body text', true),
              ($3, $4, 'Draft page', '', '', false),
              ($5, $6, 'Renamed page', '', '', true),
              ($7, 'site-banner', 'Banner text', 'Read more', '/events', true)`,
      [
        id("page"),
        pageSlugs[0],
        id("draft"),
        pageSlugs[1],
        id("renamed"),
        pageSlugs[2],
        id("banner"),
      ],
    );
    await pool.query(
      `insert into buzz_page_redirect ("fromSlug", "pageId") values ($1, $2)`,
      [id("old-address"), id("renamed")],
    );
    await pool.query(
      `insert into buzz_page_image (id, "contentType", "byteSize", width, height, bytes, etag)
       values ($1, 'image/webp', 3, 10, 10, 'AAEC', 'abc')`,
      [id("image")],
    );

    const day = 24 * 60 * 60 * 1000;
    const at = (days: number) => new Date(Date.now() + days * day);
    await pool.query(
      `insert into buzz_event (id, title, "startsAt", "checkInCode", "createdById", "archivedAt", "pointsValue", "checkInEnabled")
       values ($1, 'Live event', $4, 'SECRETCODE', $6, null, 10, true),
              ($2, 'Archived event', $4, 'ARCHIVED01', $6, now(), 10, true),
              ($3, 'Old reminder', $5, 'OLDCODE001', $6, null, 0, false)`,
      [eventIds[0], eventIds[1], eventIds[2], at(3), at(-30), users[0]],
    );

    await pool.query(
      `insert into buzz_committee_cycle (id, "closesAt", "createdAt", committees)
       values ($1, '2026-09-10T04:00:00Z', '2026-08-15T16:00:00Z', array['events','website'])`,
      [cycleId],
    );

    // The latest published election: the year sorts after any real one.
    await pool.query(
      `insert into buzz_election (id, year, title, phase, "createdAt")
       values ($1, '9999-9999', 'Board', 'published', now())`,
      [electionId],
    );
    await pool.query(
      `insert into buzz_election_position (id, "electionId", title, "sortOrder")
       values ($1, $3, 'President', 0), ($2, $3, 'Treasurer', 1)`,
      [id("president"), id("treasurer"), electionId],
    );
    await pool.query(
      `insert into buzz_election_candidate (id, "positionId", "userId", statement, status)
       values ($1, $4, $5, 's', 'approved'),
              ($2, $4, $6, 's', 'approved'),
              ($3, $4, $7, 's', 'pending')`,
      [
        id("cand-winner"),
        id("cand-runner"),
        id("cand-pending"),
        id("president"),
        users[1],
        users[2],
        users[0],
      ],
    );
    for (const [n, candidate] of [
      "cand-winner",
      "cand-winner",
      "cand-runner",
    ].entries()) {
      await pool.query(
        `insert into buzz_election_ballot (id, "positionId", "candidateId") values ($1, $2, $3)`,
        [id(`ballot-${n}`), id("president"), id(candidate)],
      );
    }
    await pool.query(
      `insert into buzz_board_photo ("userId", "contentType", "byteSize", bytes, etag)
       values ($1, 'image/webp', 3, 'AAEC', 'photo-etag')`,
      [users[1]],
    );
  });

  async function cleanup() {
    await pool.query(`delete from buzz_election where id = $1`, [electionId]);
    await pool.query(`delete from buzz_event where id = any($1)`, [eventIds]);
    await pool.query(`delete from buzz_page where slug = any($1)`, [pageSlugs]);
    await pool.query(`delete from buzz_page_image where id = $1`, [
      id("image"),
    ]);
    await pool.query(`delete from buzz_committee_cycle where id = $1`, [
      cycleId,
    ]);
    await pool.query(`delete from buzz_user where id = any($1)`, [users]);
  }

  afterAll(async () => {
    if (pool) await cleanup();
  });

  it("serves a published page, and no draft", async () => {
    const { getPublishedPage, getPublishedPageList } =
      await import("~/data/pages");

    expect(await getPublishedPage(pageSlugs[0]!)).toEqual({
      title: "Live page",
      description: "About it",
      body: "Body text",
    });
    expect(await getPublishedPage(pageSlugs[1]!)).toBeNull();

    const list = await getPublishedPageList();
    const slugs = list.map((page) => page.slug);
    expect(slugs).toContain(pageSlugs[0]!);
    expect(slugs).toContain(pageSlugs[2]!);
    expect(slugs).not.toContain(pageSlugs[1]!);
    // The banner is a published row too, but not a page.
    expect(slugs).not.toContain("site-banner");
    expect(
      list.find((page) => page.slug === pageSlugs[0])?.updatedAt,
    ).toBeInstanceOf(Date);
    expect(slugs).toEqual([...slugs].sort());
  });

  it("sends an old address to the page's current one, and not for a live slug", async () => {
    const { getPageRedirect } = await import("~/data/pages");

    expect(await getPageRedirect(id("old-address"))).toBe(pageSlugs[2]!);
    expect(await getPageRedirect(id("never-was"))).toBeNull();
    // A slug no page owns and no redirect names, and one that is reserved.
    expect(await getPageRedirect("about")).toBeNull();
    // A live page owns its own slug, so nothing redirects away from it.
    await pool.query(
      `insert into buzz_page_redirect ("fromSlug", "pageId") values ($1, $2)`,
      [pageSlugs[0], id("renamed")],
    );
    expect(await getPageRedirect(pageSlugs[0]!)).toBeNull();
  });

  it("reads the banner from the page table", async () => {
    const { getAnnouncement } = await import("~/data/announcement");

    expect(await getAnnouncement()).toMatchObject({
      message: "Banner text",
      link: { label: "Read more", href: "/events" },
    });
  });

  it("serves the calendar without the check-in code, and without archived events", async () => {
    const { getChapterEvent, getChapterEvents } =
      await import("~/data/chapter-events");

    const { upcoming, past } = await getChapterEvents();
    const upcomingIds = upcoming.map((event) => event.id);
    const pastIds = past.map((event) => event.id);
    expect(upcomingIds).toContain(eventIds[0]!);
    expect(pastIds).toContain(eventIds[2]!);
    expect([...upcomingIds, ...pastIds]).not.toContain(eventIds[1]!);

    const live = upcoming.find((event) => event.id === eventIds[0]);
    expect(live).toMatchObject({
      title: "Live event",
      reminder: false,
      description: null,
    });
    expect(live?.startsAt).toBeInstanceOf(Date);
    expect(past.find((event) => event.id === eventIds[2])?.reminder).toBe(true);
    for (const event of [...upcoming, ...past]) {
      expect(JSON.stringify(event)).not.toContain("SECRETCODE");
      expect(Object.keys(event)).not.toContain("checkInCode");
    }

    expect((await getChapterEvent(eventIds[0]!))?.title).toBe("Live event");
    expect(await getChapterEvent(eventIds[1]!)).toBeNull();
    expect(await getChapterEvent("not/an id")).toBeNull();
  });

  it("finds the open committee cycle, with its committees", async () => {
    const { getCommitteeRecruiting } =
      await import("~/data/committee-recruiting");

    const open = await getCommitteeRecruiting(new Date("2026-09-01T12:00:00Z"));
    expect(open).toMatchObject({
      id: cycleId,
      label: "Fall 2026",
      open: true,
    });
    expect(open?.committees.map((committee) => committee.id)).toEqual([
      "events",
      "website",
    ]);
    const closed = await getCommitteeRecruiting(
      new Date("2026-09-11T12:00:00Z"),
    );
    expect(closed?.open).toBe(false);
  });

  it("builds the board from the latest published election: the top vote-getter holds the seat", async () => {
    const { boardFromResults } = await import("~/data/board-seats");

    const seats = await boardFromResults();
    expect(seats).toEqual([
      {
        role: "President",
        name: "Winner",
        userId: users[1]!,
        photoVersion: "photo-etag",
      },
      // Nobody voted, and the only candidate is not approved: an open seat.
      { role: "Treasurer" },
    ]);
  });

  it("shares a seat among everyone tied at the top", async () => {
    const { boardFromResults } = await import("~/data/board-seats");
    await pool.query(
      `insert into buzz_election_ballot (id, "positionId", "candidateId") values ($1, $2, $3)`,
      [id("ballot-tie"), id("president"), id("cand-runner")],
    );

    const seats = await boardFromResults();
    expect(seats?.filter((seat) => seat.role === "President")).toHaveLength(2);
  });

  it("serves a stored page image by id, and answers a revalidation with a 304", async () => {
    const { GET } = await import("~/app/(marketing)/page-image/[id]/route");
    const context = (imageId: string) => ({
      params: Promise.resolve({ id: imageId }),
    });
    const url = "https://buzz.test/page-image/x";

    const found = await GET(new Request(url), context(id("image")));
    expect(found.status).toBe(200);
    expect(found.headers.get("content-type")).toBe("image/webp");
    expect(found.headers.get("etag")).toBe('"abc"');
    expect(Buffer.from(await found.arrayBuffer())).toEqual(
      Buffer.from("AAEC", "base64"),
    );

    const same = await GET(
      new Request(url, { headers: { "if-none-match": '"abc"' } }),
      context(id("image")),
    );
    expect(same.status).toBe(304);

    expect((await GET(new Request(url), context(id("nope")))).status).toBe(404);
  });

  it("serves a board photo only for someone who holds a seat", async () => {
    const { GET } = await import("~/app/(marketing)/board/photo/[id]/route");
    const context = (userId: string) => ({
      params: Promise.resolve({ id: userId }),
    });
    const url = "https://buzz.test/board/photo/x";

    const seated = await GET(new Request(url), context(users[1]!));
    expect(seated.status).toBe(200);
    expect(seated.headers.get("etag")).toBe('"photo-etag"');
    expect(seated.headers.get("content-type")).toBe("image/webp");

    // A member with an uploaded photo who is not on the board is not served.
    await pool.query(
      `insert into buzz_board_photo ("userId", "contentType", "byteSize", bytes, etag)
       values ($1, 'image/webp', 3, 'AAEC', 'other')`,
      [users[2]!],
    );
    expect((await GET(new Request(url), context(users[0]!))).status).toBe(404);
  });
});
