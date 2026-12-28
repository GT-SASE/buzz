/**
 * The public pages read the Go backend's tables with plain SQL. This runs each
 * loader against a real Postgres (TEST_DATABASE_URL, migrated by goose: `bun run
 * db:migrate`), so a column or table the SQL names wrongly fails here and not on
 * the site. It seeds rows with ids and slugs of its own and removes them after.
 */
import {
  afterAll,
  afterEach,
  beforeAll,
  describe,
  expect,
  it,
  mock,
} from "bun:test";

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
  // For titles and positions that several people hold. Ben has no officer access.
  const directors = [id("ann"), id("ben"), id("cal"), id("dee"), id("eli")];
  const [ann, ben, cal, dee, eli] = directors as [
    string,
    string,
    string,
    string,
    string,
  ];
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

    for (const user of directors) {
      await pool.query(
        `insert into buzz_user (id, email, name, role) values ($1, $2, $1, $3)`,
        [user, `${user}@example.test`, user === ben ? "MEMBER" : "ADMIN"],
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

  const special = [id("first"), id("second"), id("third")];
  const holder = (election: number) => users[election]!;
  /** A published election with a seat "Seat n" for each of `seats`. */
  async function publish(
    election: number,
    day: string,
    seats: readonly number[],
  ) {
    await publishPositions(
      election,
      day,
      seats.map((seat) => [`Seat ${seat}`, holder(election)]),
    );
  }
  /** A published election with these positions, each won by its holder if any. */
  async function publishPositions(
    election: number,
    day: string,
    positions: readonly (readonly [string, string | null])[],
  ) {
    const electionRow = special[election]!;
    await pool.query(
      `insert into buzz_election (id, year, title, phase, "createdAt")
       values ($1, '2090-2091', 'Later', 'published', $2)`,
      [electionRow, day],
    );
    for (const [order, [title, winner]] of positions.entries()) {
      const row = `${electionRow}-${order}`;
      await pool.query(
        `insert into buzz_election_position (id, "electionId", title, "sortOrder")
         values ($1, $2, $3, $4)`,
        [row, electionRow, title, order],
      );
      if (!winner) continue;
      await pool.query(
        `insert into buzz_election_candidate (id, "positionId", "userId", statement, status)
         values ($1, $1, $2, 's', 'approved')`,
        [row, winner],
      );
      await pool.query(
        `insert into buzz_election_ballot (id, "positionId", "candidateId") values ($1, $1, $1)`,
        [row],
      );
    }
  }
  /** A published election of one "Events Director" position, with each total. */
  async function directorsElection(
    election: number,
    day: string,
    seats: number,
    totals: readonly (readonly [string, number])[],
    fillers = 0,
  ) {
    const electionRow = special[election]!;
    await pool.query(
      `insert into buzz_election (id, year, title, phase, "createdAt")
       values ($1, '2090-2091', 'Directors', 'published', $2)`,
      [electionRow, day],
    );
    const position = `${electionRow}-directors`;
    await pool.query(
      `insert into buzz_election_position (id, "electionId", title, "sortOrder", seats)
       values ($1, $2, 'Events Director', 0, $3)`,
      [position, electionRow, seats],
    );
    // Positions nobody ran for, so that a special election is not the main one.
    for (let n = 1; n <= fillers; n++) {
      await pool.query(
        `insert into buzz_election_position ("electionId", title, "sortOrder")
         values ($1, $2, $3)`,
        [electionRow, `Seat ${n}`, n],
      );
    }
    for (const [user, points] of totals) {
      const candidate = `${position}-${user}`;
      await pool.query(
        `insert into buzz_election_candidate (id, "positionId", "userId", statement, status)
         values ($1, $2, $3, 's', 'approved')`,
        [candidate, position, user],
      );
      await pool.query(
        `insert into buzz_election_ballot (id, "positionId", "candidateId", points)
         values ($1, $2, $1, $3)`,
        [candidate, position, points],
      );
    }
  }
  const eventsDirectors = async () => {
    const { boardFromResults } = await import("~/data/board-seats");
    return (await boardFromResults())
      ?.filter((seat) => seat.role === "Events Director")
      .map((seat) => seat.userId);
  };
  const held = async () => {
    const { boardFromResults } = await import("~/data/board-seats");
    return (await boardFromResults())?.map((seat) => seat.userId);
  };
  afterEach(async () => {
    await pool.query(`delete from buzz_election where id = any($1)`, [special]);
    // A test that removes a director's account or access puts it back.
    await pool.query(
      `update buzz_user set email = id || '@example.test' where id = any($1)`,
      [directors],
    );
    await pool.query(`update buzz_user set role = 'ADMIN' where id = $1`, [
      dee,
    ]);
  });

  async function cleanup() {
    await pool.query(`delete from buzz_site_content where section = 'faq'`);
    await pool.query(`delete from buzz_election where id = any($1)`, [
      [electionId, ...special],
    ]);
    await pool.query(`delete from buzz_event where id like $1 || '-event%'`, [
      run,
    ]);
    await pool.query(`delete from buzz_page where slug = any($1)`, [pageSlugs]);
    await pool.query(`delete from buzz_committee_cycle where id = $1`, [
      cycleId,
    ]);
    await pool.query(`delete from buzz_user where id = any($1)`, [
      [...users, ...directors],
    ]);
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
    // Somebody came, so it was SASE's own event and not a listing.
    await pool.query(
      `insert into buzz_event_check_in ("eventId", "userId", method, "pointsEarned")
       values ($1, $2, 'manual', 0)`,
      [eventIds[2], users[0]],
    );
    expect((await getChapterEvent(eventIds[2]!))?.reminder).toBe(false);
    await pool.query(`delete from buzz_event_check_in where "eventId" = $1`, [
      eventIds[2],
    ]);
    for (const event of [...upcoming, ...past]) {
      expect(JSON.stringify(event)).not.toContain("SECRETCODE");
      expect(Object.keys(event)).not.toContain("checkInCode");
    }

    expect((await getChapterEvent(eventIds[0]!))?.title).toBe("Live event");
    expect(await getChapterEvent(eventIds[1]!)).toBeNull();
    expect(await getChapterEvent("not/an id")).toBeNull();
  });

  it("keeps every event of every year, filed by Atlanta's school year", async () => {
    const events = await import("~/data/chapter-events");
    const { getChapterEvents, getEventDays, getSchoolYearEvents } = events;
    const prefix = id("event-many");
    const insert = (kind: string, count: number, from: string, gap: string) =>
      pool.query(
        `insert into buzz_event (id, title, "startsAt", "checkInCode", "createdById")
         select $1 || '-' || n, 'Many', $2::timestamptz + n * $3::interval,
                substr(md5($1 || n), 1, 12), $4
         from generate_series(0, $5::int - 1) n`,
        [`${prefix}-${kind}`, from, gap, users[0], count],
      );
    // Five school years of weekly events, then more upcoming ones than the old
    // limit of 80.
    await insert("weekly", 260, "2011-09-01T22:00:00Z", "7 days");
    await insert("soon", 100, new Date().toISOString(), "1 day");
    // Either side of midnight in Atlanta on July 25th and on January 1st.
    const edges = {
      july24: "2012-07-25T03:59:59Z",
      july25: "2012-07-25T04:00:00Z",
      december31: "2013-01-01T04:59:59Z",
      january1: "2013-01-01T05:00:00Z",
    };
    for (const [name, at] of Object.entries(edges)) {
      await insert(name, 1, at, "0");
    }

    const mine = (list: { id: string }[]) =>
      list.map((e) => e.id).filter((i) => i.startsWith(prefix));

    expect(mine(await events.getEventsSince())).toHaveLength(364);
    expect(mine((await getChapterEvents()).upcoming)).toHaveLength(100);

    const first = mine(await getSchoolYearEvents("2011-2012"));
    const second = mine(await getSchoolYearEvents("2012-2013"));
    expect(first).toContain(`${prefix}-july24-0`);
    expect(first).not.toContain(`${prefix}-july25-0`);
    expect(second).toContain(`${prefix}-july25-0`);
    expect(second).toContain(`${prefix}-december31-0`);
    expect(second).toContain(`${prefix}-january1-0`);

    // One entry per Atlanta day, and both sides of each midnight are days.
    const days = (await getEventDays()).map((d) => d.startsAt.toISOString());
    for (const at of Object.values(edges)) {
      expect(days).toContain(new Date(at).toISOString());
    }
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

  it("shows the code's text until a section is saved, then the saved text", async () => {
    const { getFaqs } = await import("~/data/site-content");

    expect((await getFaqs()).length).toBeGreaterThan(1);

    const item = {
      id: id("faq"),
      q: "Saved?",
      a: "Yes.",
      group: "joining",
      onJoin: true,
    };
    // Two saves: the newer row is the live one.
    await pool.query(
      `insert into buzz_site_content (section, version, content, "updatedById")
       values ('faq', 2, $1, $3), ('faq', 1, $2, $3)`,
      [
        JSON.stringify({ items: [item] }),
        JSON.stringify({ items: [] }),
        users[0],
      ],
    );
    expect(await getFaqs()).toEqual([item]);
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

  // Dated far ahead, so that the two years before the newest of them hold these
  // elections alone.
  it.each([
    ["a special election a month later", [["2090-05-01", [3]]], { 3: 1 }],
    ["one 11 and a half months later", [["2091-03-15", [3]]], { 3: 1 }],
    ["one 14 months later", [["2091-06-01", [3]]], { 3: 1 }],
    [
      "two special elections in a row",
      [
        ["2090-09-01", [3]],
        ["2091-06-01", [3, 5]],
      ],
      { 3: 2, 5: 2 },
    ],
  ] as const)("keeps the board through %s", async (_, later, over) => {
    const all = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12];
    await publish(0, "2090-04-01", all);
    for (const [index, [day, seats]] of later.entries()) {
      await publish(index + 1, day, seats);
    }
    const taken: Record<number, number> = over;
    expect(await held()).toEqual(all.map((seat) => holder(taken[seat] ?? 0)));
  });

  it("keeps two of three directors, and replaces the one who lost access", async () => {
    const title = "Events Director";
    // Enough other positions that one seat stays under a third of the board.
    const others = [1, 2, 3, 4, 5, 6].map((n) => [`Other ${n}`, null] as const);
    await publishPositions(0, "2090-04-01", [
      [title, ann],
      [title, ben],
      [title, cal],
      ...others,
    ]);
    await publishPositions(1, "2090-09-01", [[title, dee]]);
    expect(await eventsDirectors()).toEqual([dee, ann, cal]);

    // The winner's account goes: an open seat, and the one they replaced stays out.
    await pool.query(
      `update buzz_user set email = 'removed-' || id || '@removed.invalid' where id = $1`,
      [dee],
    );
    expect(await eventsDirectors()).toEqual([ann, cal, undefined]);

    // A seat nobody voted in replaces no one.
    await publishPositions(2, "2090-10-01", [[title, null]]);
    expect(await eventsDirectors()).toEqual([ann, cal, undefined]);
  });

  const severalSeats: [string, number, Record<string, number>, string[]][] = [
    [
      "the most points",
      3,
      { cal: 9, ben: 7, ann: 5, dee: 1 },
      ["cal", "ben", "ann"],
    ],
    [
      "an open seat past the candidates",
      3,
      { ann: 3, ben: 2 },
      ["ann", "ben", ""],
    ],
    [
      "everyone level on the last seat",
      2,
      { ann: 3, ben: 2, cal: 2 },
      ["ann", "ben", "cal"],
    ],
  ];
  it.each(severalSeats)(
    "gives several seats to %s",
    async (_, seats, totals, winners) => {
      const who: Record<string, string> = { ann, ben, cal, dee };
      await directorsElection(
        0,
        "2090-04-01",
        seats,
        Object.entries(totals).map(([name, points]) => [who[name]!, points]),
      );
      expect(await eventsDirectors()).toEqual(winners.map((name) => who[name]));
    },
  );

  it("replaces the director without officer access when a special election fills one seat of a position", async () => {
    await directorsElection(
      0,
      "2090-04-01",
      3,
      [
        [cal, 9],
        [ben, 7],
        [ann, 5],
      ],
      3,
    );
    await directorsElection(1, "2090-05-01", 1, [[dee, 2]]);
    expect(await eventsDirectors()).toEqual([dee, cal, ann]);
  });

  it("keeps the clear winner when a runoff fills a tied last seat", async () => {
    await directorsElection(
      0,
      "2090-04-01",
      2,
      [
        [ann, 3],
        [cal, 2],
        [dee, 2],
      ],
      3,
    );
    await directorsElection(1, "2090-05-01", 1, [[dee, 1]]);
    expect(await eventsDirectors()).toEqual([dee, ann]);
  });

  it("lets officer access settle a tie for good", async () => {
    // Cal and Dee tied, and Cal was given access. Ben then left.
    await pool.query(`update buzz_user set role = 'MEMBER' where id = $1`, [
      dee,
    ]);
    await directorsElection(
      0,
      "2090-04-01",
      3,
      [
        [ann, 9],
        [ben, 7],
        [cal, 5],
        [dee, 5],
      ],
      3,
    );
    await directorsElection(1, "2090-05-01", 1, [[eli, 1]]);
    expect(await eventsDirectors()).toEqual([eli, ann, cal]);
  });

  it("is replaced by the next main election, whatever its size", async () => {
    await publish(0, "2090-04-01", [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12]);
    await publish(1, "2090-09-01", [3]);
    await publish(2, "2091-04-01", [1, 2, 4, 5, 6, 7]);
    expect(await held()).toEqual([1, 2, 4, 5, 6, 7].map(() => holder(2)));
  });
});
