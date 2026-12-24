// Seeds a migrated scratch database with what the public pages read, so axe
// (scripts/axe-marketing.mjs) sees a calendar, a board, a recruiting notice, a
// banner and a CMS page, and not only their empty states.
//
//   TEST_DATABASE_URL=<local scratch db, migrated> bun scripts/axe-seed.mjs
//
// Build the site with DATABASE_URL set to the same database afterwards: the
// loaders read it at `next build`. Refuses a database holding rows it did not
// write, and a URL that is not a local one (tests/setup/guard.ts). Every id
// starts with `axe-`, so a second run replaces the first. Dates are relative to
// today, because "upcoming" and "open" are decided against the clock.
//
// Imported by the axe script too, for `routes`: the pages this data adds, and
// a line of text each must show, which tells a build that saw no data from one
// that did.
import { SQL } from "bun";

import { monthKeyOf } from "../sites/web/src/lib/event-time.ts";
import { schoolYear, semester } from "../sites/web/src/lib/terms.ts";
import { guardTestDatabase } from "../tests/setup/guard.ts";

const DAY = 86_400_000;
const today = new Date();
// The same hour every run, so the day an event lands on does not depend on when
// the seed or the axe script started.
const at = (days) => {
  const when = new Date(today.getTime() + days * DAY);
  when.setUTCHours(22, 0, 0, 0);
  return when;
};

const BANNER = "Spring kickoff is open to everyone";
const EVENT = {
  next: { id: "axe-event-next", title: "General Body Meeting: Kickoff" },
};
// Over a year back, so it is always in an earlier school year and on that
// year's own page.
const OLD = { days: -400, title: "Lunar New Year potluck" };
const PAGE = { slug: "axe-handbook", title: "Chapter handbook" };
const NAME = "Avery Chen";

// A banner is on every page; the rest are the pages the data fills.
export const routes = [
  { path: "/", has: EVENT.next.title },
  // This month's calendar: the next event can fall in the month after.
  { path: "/events", has: BANNER },
  { path: "/join", has: "Applications close" },
  { path: "/sponsors", has: BANNER },
  { path: "/board", has: NAME },
  { path: "/faq", has: BANNER },
  { path: `/events/${EVENT.next.id}`, has: EVENT.next.title },
  { path: `/events/month/${monthKeyOf(at(3))}`, has: EVENT.next.title },
  { path: `/events/archive/${schoolYear(at(OLD.days))}`, has: OLD.title },
  { path: "/website-team", has: "Applications for" },
  { path: `/${PAGE.slug}`, has: "Order of a meeting" },
];

const officer = "axe-user-officer";
const personId = (name) =>
  `axe-user-${name.toLowerCase().replace(/\W+/g, "-")}`;

const events = [
  {
    ...EVENT.next,
    days: 3,
    location: "Klaus Advanced Computing, room 1456",
    description:
      "Meet the board, hear what the chapter has planned this semester, and sign up for a committee.\n\nFood is on us.",
  },
  {
    id: "axe-event-long",
    title:
      "Resume workshop with recruiters from a company whose name needs more than one line to print",
    days: 5,
    location: "Student Center Ballroom, second floor, east wing entrance",
    description:
      "Bring a printed copy and a laptop. Recruiters read resumes one on one for fifteen minutes each, so arrive early and sign up at the door. ".repeat(
        3,
      ),
  },
  {
    id: "axe-event-same-day",
    title: "Officer office hours",
    days: 3,
    location: "SASE office",
  },
  { id: "axe-event-bare", title: "Board game social", days: 10 },
  {
    id: "axe-event-reminder",
    title: "Campus career fair",
    days: 14,
    location: "McCamish Pavilion",
    description: "Not hosted by SASE. Listed so members can plan around it.",
    points: 0,
    checkIn: false,
  },
  {
    id: "axe-event-past-1",
    title: "Fall welcome cookout",
    days: -9,
    location: "Tech Green",
    description:
      "Burgers, lawn games, and the first look at this year's board.",
  },
  {
    id: "axe-event-past-2",
    title: "Mock interview night",
    days: -20,
    location: "Van Leer C457",
    description: "Practice with alumni, then trade notes over pizza.",
  },
  {
    id: "axe-event-past-3",
    title: "Alumni panel",
    days: -45,
    location: "Clough 152",
    description: "Four alumni on their first year at work.",
  },
  {
    id: "axe-event-past-4",
    title: "Hack night",
    days: -75,
    description: "Build something small. Ship it by midnight.",
  },
  { ...OLD, id: "axe-event-past-old", location: "Exhibition Hall" },
];

// [position, [[candidate, ballots], ...]]. Equal ballots at the top share the
// seat (three Events Directors), and a position nobody ran for stays open.
const seats = [
  [
    "President",
    [
      [NAME, 5],
      ["Jordan Ellis", 2],
    ],
  ],
  ["Internal Vice President", [["Priya Nair", 3]]],
  ["External Vice President", [["Mateo Alvarez", 4]]],
  ["Secretary", [["Hana Kim", 2]]],
  ["Treasurer", [["Samir Patel", 3]]],
  [
    "Events Director",
    [
      ["Lena Fischer", 2],
      ["Tomas Novak", 2],
      ["Ife Okafor", 2],
    ],
  ],
  ["Marketing Director", [["Wen Zhao", 1]]],
  ["Historian", []],
];

// A 1x1 WebP: what the board photo table holds, base64 text.
const PHOTO = "UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA";

const handbook = `# Chapter handbook

SASE at Georgia Tech runs on **volunteers**, and this page is a *sample* of every block a page can hold.

## Meetings

- General body meetings are open to every student.
- Check in at the door with the [member portal](/portal/start).
- Conference details are on the [national site](https://example.com/sase).

### Order of a meeting

1. Welcome and announcements
2. Guest speaker
3. Social time

| Committee | Meets | Lead |
| --- | --- | --- |
| Events | Mondays | Priya Nair |
| Marketing | Tuesdays | Wen Zhao |

> Showing up is the whole requirement.

---

![SASE members at a workshop](/photos/workshop.jpg)

Run \`bun run dev\` to start the site.

\`\`\`
bun run build
\`\`\`
`;

async function seed(sql) {
  const [{ others }] = await sql`
    select (
      (select count(*) from buzz_user where id not like 'axe-%') +
      (select count(*) from buzz_event where id not like 'axe-%') +
      (select count(*) from buzz_page where id not like 'axe-%') +
      (select count(*) from buzz_election where id not like 'axe-%') +
      (select count(*) from buzz_committee_cycle where "createdById" is distinct from ${officer})
    )::int as others`;
  if (others > 0) {
    throw new Error(
      `refusing to seed a database with ${others} row(s) this seed did not write`,
    );
  }

  await sql.begin(async (tx) => {
    // Our own rows from an earlier run. Events first: their creator has no cascade.
    await tx`delete from buzz_event where id like 'axe-%'`;
    await tx`delete from buzz_election where id like 'axe-%'`;
    await tx`delete from buzz_page where id like 'axe-%'`;
    await tx`delete from buzz_committee_cycle where "createdById" = ${officer}`;
    await tx`delete from buzz_user where id like 'axe-%'`;

    const user = async (id, name) =>
      tx`insert into buzz_user (id, email, name, "emailVerified") values (${id}, ${id + "@example.test"}, ${name}, now())`;
    await user(officer, "Chapter Officer");

    for (const event of events) {
      await tx`
        insert into buzz_event (id, title, description, location, "startsAt", "pointsValue", "checkInCode", "checkInEnabled", "createdById")
        values (${event.id}, ${event.title}, ${event.description ?? null}, ${event.location ?? null},
                ${at(event.days)}, ${event.points ?? 10}, ${event.id.slice(-12)}, ${event.checkIn ?? true}, ${officer})`;
    }

    // The banner and a page, both written by an officer in the page builder.
    await tx`
      insert into buzz_page (id, slug, title, description, body, published, "createdById")
      values ('axe-page-banner', 'site-banner', ${BANNER}, 'See the calendar', '/events', true, ${officer}),
             ('axe-page-handbook', ${PAGE.slug}, ${PAGE.title}, 'How the chapter runs, in one page.', ${handbook}, true, ${officer}),
             ('axe-page-draft', 'axe-draft', 'Draft, not public', '', 'Not shown.', false, ${officer})`;

    // Recruiting that is open now, for the semester the clock is in.
    await tx`
      insert into buzz_committee_cycle (id, "closesAt", "createdAt", "createdById", committees)
      values (${semester(today)}, ${at(21)}, ${at(-2)}, ${officer}, array['events','marketing','treasury','website'])`;

    // A published election: the board page lists its winners.
    await tx`
      insert into buzz_election (id, year, title, phase, "createdById")
      values ('axe-election', '2026-2027', 'Executive board', 'published', ${officer})`;
    let n = 0;
    for (const [order, [title, candidates]] of seats.entries()) {
      const position = `axe-position-${order}`;
      await tx`
        insert into buzz_election_position (id, "electionId", title, "sortOrder")
        values (${position}, 'axe-election', ${title}, ${order})`;
      for (const [name, ballots] of candidates) {
        const person = personId(name);
        const [known] =
          await tx`select 1 as x from buzz_user where id = ${person}`;
        if (!known) await user(person, name);
        const candidate = `axe-candidate-${n}`;
        await tx`
          insert into buzz_election_candidate (id, "positionId", "userId", statement, status)
          values (${candidate}, ${position}, ${person}, 'I would like to serve.', 'approved')`;
        for (let ballot = 0; ballot < ballots; ballot++) {
          await tx`
            insert into buzz_election_ballot (id, "positionId", "candidateId")
            values (${`axe-ballot-${n}-${ballot}`}, ${position}, ${candidate})`;
        }
        n++;
      }
    }
    await tx`
      insert into buzz_board_photo ("userId", "contentType", "byteSize", bytes, etag)
      values (${personId(NAME)}, 'image/webp', ${Buffer.from(PHOTO, "base64").length}, ${PHOTO}, 'axe-photo')`;
  });
}

if (import.meta.main) {
  const guard = guardTestDatabase(process.env);
  if (!guard.ok) throw new Error(guard.reason);
  // Bun SQL reads a `path` query key as a Unix socket and ignores the host, and
  // sends every other key to the server, so a query string could point this past
  // the guard. Only sslmode may stay.
  const extra = [...new URL(process.env.TEST_DATABASE_URL).searchParams.keys()];
  if (extra.some((key) => key !== "sslmode")) {
    throw new Error(
      `TEST_DATABASE_URL may carry only sslmode, not ${extra.join(", ")}`,
    );
  }
  const sql = new SQL(process.env.TEST_DATABASE_URL);
  try {
    await seed(sql);
    console.log(
      `seeded ${events.length} events, ${seats.length} board positions, a banner, a page and a recruiting cycle`,
    );
  } finally {
    await sql.close();
  }
}
