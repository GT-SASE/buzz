import type { SQL } from "bun";

import { nextSemester, semester } from "../../packages/api/src/terms";

import { CASES as announcementHeadshot } from "./announcement-headshot";
import { CASES as election } from "./election";
import { CASES as electionOfficer } from "./election-officer";
import { CASES as eventMember } from "./event-member";
import { CASES as eventReads } from "./event-reads";
import { CASES as eventWrites } from "./event-writes";
import { AUDIT_CASES } from "./cases/audit";
import { CHAPTER_CASES } from "./cases/chapter";
import type { Case, TsCall, Who } from "./harness";
import { CASES as mentorship } from "./mentorship";
import { CASES as mentorshipOfficer } from "./mentorship-officer";

/**
 * The parity cases: one or more per procedure in `GO` or `SHADOW`
 * (`tests/api/backend-routing.test.ts` fails when one has none). A case names
 * who calls and what TypeScript answers; the harness asks Go the same thing and
 * compares answers and table rows.
 */

/**
 * TypeScript's `auth.whoami`. It has no procedure, so this is what one would
 * be: the signed-in user as `auth()` makes it, behind the real
 * `protectedProcedure`, with an unset name as `null` like the Go conversion.
 */
async function whoami({ session }: TsCall) {
  const { createCallerFactory, createTRPCRouter, protectedProcedure } =
    await import("../../packages/api/src/trpc");
  const router = createTRPCRouter({
    auth: createTRPCRouter({
      whoami: protectedProcedure.query(({ ctx }) => {
        const { id, email, name, role } = ctx.session.user;
        return { id, email, name: name ?? null, role };
      }),
    }),
  });
  return createCallerFactory(router)({
    session,
    headers: new Headers(),
    db: undefined,
  } as never).auth.whoami();
}

const whoamiAs = (who: Who, name: string): Case => ({
  name: `auth.whoami: ${name}`,
  path: "auth.whoami",
  as: who,
  readOnly: true,
  ts: whoami,
});

// The fixed callers are users "parity-<who>" (see harness.ts).
const MEMBER = "parity-member";

const savedPreferences = (sql: SQL) =>
  sql`insert into public.buzz_notification_preference ("userId", "eventEmails", "electionEmails") values (${MEMBER}, false, true)`;

const savedResume = (sql: SQL) =>
  sql`insert into public.buzz_resume ("userId", "fileName", "mimeType", "byteSize", "fileBytes", "uploadedAt")
      values (${MEMBER}, 'resume.pdf', 'application/pdf', 13, ${Buffer.from("%PDF-1.4 test").toString("base64")}, '2026-09-06T12:00:00Z')`;

// P14. The members the member cases act on, and an afternoon of attendance.
const SUPER = "parity-superAdmin";
const TARGET = "parity-target";

const people = async (sql: SQL) => {
  await sql`insert into public.buzz_user (id, name, email, role) values
    ('parity-alice', 'Alice 100% Club', 'alice@parity.test', 'MEMBER'),
    ('parity-bob', null, 'bob@parity.test', 'MEMBER'),
    (${TARGET}, 'Target Member', 'target@parity.test', 'MEMBER')`;
};

/** Three events (one archived) and what the members did at them. */
const attendance = async (sql: SQL) => {
  await people(sql);
  await sql`insert into public.buzz_event (id, title, "startsAt", location, "checkInCode", "createdById") values
    ('parity-ev-1', 'Fall Kickoff', now() - interval '40 days', 'Klaus Atrium', 'PARITY01', ${OFFICER}),
    ('parity-ev-2', 'Resume Workshop', now() - interval '3 days', null, 'PARITY02', ${OFFICER}),
    ('parity-ev-3', 'Archived Social', now() - interval '2 days', null, 'PARITY03', ${OFFICER})`;
  await sql`update public.buzz_event set "archivedAt" = now() where id = 'parity-ev-3'`;
  await sql`insert into public.buzz_event_check_in ("eventId", "userId", method, "pointsEarned", "checkedInAt") values
    ('parity-ev-1', ${MEMBER}, 'code', 10, now() - interval '40 days'),
    ('parity-ev-2', ${MEMBER}, 'manual', 15, now() - interval '3 days'),
    ('parity-ev-3', ${MEMBER}, 'code', 99, now() - interval '2 days'),
    ('parity-ev-1', 'parity-alice', 'code', 10, now() - interval '39 days'),
    ('parity-ev-2', 'parity-alice', 'code', 15, now() - interval '3 days')`;
  await sql`insert into public.buzz_points_ledger ("userId", delta, reason, source, "eventId", at) values
    (${MEMBER}, 10, 'check-in', 'check_in', 'parity-ev-1', now() - interval '40 days'),
    (${MEMBER}, 15, 'check-in', 'manual_check_in', 'parity-ev-2', now() - interval '3 days'),
    (${MEMBER}, 99, 'check-in', 'check_in', 'parity-ev-3', now() - interval '2 days'),
    ('parity-alice', 10, 'check-in', 'check_in', 'parity-ev-1', now() - interval '39 days'),
    ('parity-alice', 15, 'check-in', 'check_in', 'parity-ev-2', now() - interval '3 days'),
    ('parity-bob', 15, 'check-in', 'check_in', 'parity-ev-2', now() - interval '2 days'),
    ('parity-bob', -15, 'removed', 'check_in_removed', 'parity-ev-2', now() - interval '1 day')`;
};

const withProfile = async (sql: SQL) => {
  await people(sql);
  await sql`insert into public.buzz_member_profile ("userId", "graduationYear") values (${MEMBER}, 2028), ('parity-alice', 2027)`;
};

const hiddenName = async (sql: SQL) => {
  await attendance(sql);
  await sql`insert into public.buzz_leaderboard_preference ("userId", "hideName") values ('parity-alice', true), (${MEMBER}, true)`;
};

const withSessions = async (sql: SQL) => {
  await people(sql);
  await sql`insert into public.buzz_session ("sessionToken", "userId", expires) values
    ('parity-target-1', ${TARGET}, now() + interval '1 day'),
    ('parity-target-2', ${TARGET}, now() + interval '2 days')`;
};

/** One case of a procedure the router answers itself, on the default `ts`. */
const call = (path: string, name: string, rest: Partial<Case> = {}): Case => ({
  name: `${path}: ${name}`,
  path,
  as: "member",
  ...rest,
});

// ---- committee ------------------------------------------------------------
//
// The cycles are cut from the real clock, a week either side of now, because
// both sides run within seconds of each other and the `-tags parity` fixed
// clock is not built. The semester ids come from the same `semester` the
// procedures use.

const DAY = 86_400_000;
const ALL = ["events", "marketing", "treasury", "website"];
const current = () => semester(new Date());

/** A recruiting window of the current semester: open since last week. */
async function cycle(
  sql: SQL,
  { id = current(), closes = DAY * 7, committees = ALL } = {},
) {
  await sql`insert into public.buzz_committee_cycle (id, "closesAt", "createdAt", committees)
    values (${id}, ${new Date(Date.now() + closes)}, ${new Date(Date.now() - 7 * DAY)}, ${`{${committees.join(",")}}`}::varchar(16)[])`;
}

/** The application `parity-app-<who>` of a member, to the current semester. */
async function applied(
  sql: SQL,
  who: Who,
  { status = "submitted", notes = null as string | null } = {},
) {
  await sql`insert into public.buzz_committee_application (id, "userId", cycle, "wantsTreasury", "treasuryWhy", "discordHandle", status, "officerNotes")
    values (${`parity-app-${who}`}, ${`parity-${who}`}, ${current()}, true, 'Budgets.', 'parity', ${status}, ${notes})`;
}

/** What a member sends to apply for treasury, with the padding zod trims. */
const treasury = {
  discordHandle: "  parity  ",
  wantsEvents: false,
  wantsMarketing: false,
  wantsTreasury: true,
  treasuryWhy: "  I want to learn the budget.  ",
  comments: "   ",
};

/** The mail and the channel are unset on the Go side, so they are on this one. */
async function withoutMail<T>(run: () => Promise<T>): Promise<T> {
  const names = [
    "GMAIL_USER",
    "GMAIL_APP_PASSWORD",
    "NOTIFY_DISCORD_WEBHOOK_URL",
  ];
  const saved = names.map((name) => process.env[name]);
  for (const name of names) delete process.env[name];
  try {
    return await run();
  } finally {
    names.forEach((name, i) => {
      if (saved[i] === undefined) delete process.env[name];
      else process.env[name] = saved[i];
    });
  }
}

type Seed = (sql: SQL) => Promise<void>;
type Procedures = Record<string, (input: unknown) => Promise<unknown>>;

const committee = (
  proc: string,
  name: string,
  as: Who,
  input?: unknown,
  extra: { seed?: Seed; readOnly?: boolean; mail?: boolean } = {},
): Case => ({
  name: `committee.${proc}: ${name}`,
  path: `committee.${proc}`,
  as,
  input,
  readOnly: extra.readOnly,
  seed: extra.seed,
  // setStatus may email the applicant: never from a parity run.
  ts: extra.mail
    ? (call) =>
        withoutMail(() =>
          (call.caller.committee as unknown as Procedures)[proc]!(call.input),
        )
    : undefined,
});

const open: Seed = (sql) => cycle(sql);
const openWithApp: Seed = async (sql) => {
  await cycle(sql);
  await applied(sql, "member", { notes: "do not leak this" });
};
const inbox =
  (status: string): Seed =>
  async (sql) => {
    await cycle(sql);
    await applied(sql, "member", { status });
  };
const query = { readOnly: true };

const COMMITTEE: Case[] = [
  // mine
  committee(
    "mine",
    "an application, without the officer notes",
    "member",
    undefined,
    { ...query, seed: openWithApp },
  ),
  committee("mine", "an open cycle and no application", "member", undefined, {
    ...query,
    seed: open,
  }),
  committee("mine", "no cycle opened", "member", undefined, query),
  committee("mine", "a cycle that has closed", "member", undefined, {
    ...query,
    seed: async (sql) => {
      await cycle(sql, { closes: -DAY });
      await applied(sql, "member");
    },
  }),
  committee("mine", "no session is refused", "anonymous", undefined, query),

  // submit
  committee("submit", "a first application, trimmed", "member", treasury, {
    seed: open,
  }),
  committee(
    "submit",
    "rewrites an application in the inbox",
    "member",
    { ...treasury, wantsEvents: true, eventsWhy: "Run socials." },
    { seed: inbox("submitted") },
  ),
  committee(
    "submit",
    "drops answers of a committee not picked",
    "member",
    { ...treasury, eventsWhy: "Not picked." },
    { seed: open },
  ),
  committee("submit", "refuses a row in review", "member", treasury, {
    seed: inbox("interviewing"),
  }),
  committee("submit", "refuses when no cycle is open", "member", treasury),
  committee(
    "submit",
    "refuses a committee the cycle is not taking",
    "member",
    treasury,
    {
      seed: (sql) => cycle(sql, { committees: ["website"] }),
    },
  ),
  committee(
    "submit",
    "refuses no committee at all",
    "member",
    {
      discordHandle: "parity",
      wantsEvents: false,
      wantsMarketing: false,
      wantsTreasury: false,
    },
    { seed: open },
  ),
  committee(
    "submit",
    "refuses a committee with no why",
    "member",
    {
      discordHandle: "parity",
      wantsEvents: true,
      wantsMarketing: false,
      wantsTreasury: true,
    },
    { seed: open },
  ),
  committee("submit", "no session is refused", "anonymous", treasury, {
    seed: open,
  }),
  // zod 4 counts a string's limits in code points: an emoji is 1, though
  // JavaScript's `.length` says 2.
  committee(
    "submit",
    "a handle of 80 emoji",
    "member",
    { ...treasury, discordHandle: ` ${"😀".repeat(80)} ` },
    { seed: open },
  ),
  committee(
    "submit",
    "a handle of 81 emoji is over the limit",
    "member",
    { ...treasury, discordHandle: "😀".repeat(81) },
    { seed: open },
  ),
  committee(
    "submit",
    "an answer of 2000 emoji",
    "member",
    { ...treasury, treasuryWhy: "😀".repeat(2000) },
    { seed: open },
  ),
  committee(
    "submit",
    "an answer of 2001 emoji is over the limit",
    "member",
    { ...treasury, treasuryWhy: "😀".repeat(2001) },
    { seed: open },
  ),

  // withdraw
  committee("withdraw", "an application in the inbox", "member", undefined, {
    seed: inbox("submitted"),
  }),
  committee("withdraw", "nothing to withdraw", "member", undefined, {
    seed: open,
  }),
  committee("withdraw", "refuses a row in review", "member", undefined, {
    seed: inbox("accepted"),
  }),

  // list
  committee("list", "the current cycle, newest first", "officer", undefined, {
    ...query,
    seed: async (sql) => {
      await cycle(sql);
      await applied(sql, "member", { notes: "strong" });
      await applied(sql, "nameless");
    },
  }),
  committee(
    "list",
    "a named cycle",
    "officer",
    { cycle: current() },
    { ...query, seed: openWithApp },
  ),
  committee("list", "no cycle opened", "officer", undefined, query),
  committee("list", "a member is refused", "member", undefined, query),

  // byId
  committee(
    "byId",
    "an application with its notes and applicant",
    "officer",
    { id: "parity-app-member" },
    { ...query, seed: openWithApp },
  ),
  committee(
    "byId",
    "an applicant with no name",
    "officer",
    { id: "parity-app-nameless" },
    {
      ...query,
      seed: async (sql) => {
        await cycle(sql);
        await applied(sql, "nameless");
      },
    },
  ),
  committee(
    "byId",
    "an application that is not there",
    "officer",
    { id: "missing" },
    query,
  ),
  committee(
    "byId",
    "a member is refused",
    "member",
    { id: "parity-app-member" },
    { ...query, seed: openWithApp },
  ),

  // setStatus
  committee(
    "setStatus",
    "to interviewing",
    "officer",
    { id: "parity-app-member", status: "interviewing" },
    { seed: openWithApp, mail: true },
  ),
  committee(
    "setStatus",
    "to accepted, with the email not configured",
    "officer",
    { id: "parity-app-member", status: "accepted" },
    { seed: openWithApp, mail: true },
  ),
  committee(
    "setStatus",
    "to the status it has",
    "officer",
    { id: "parity-app-member", status: "submitted" },
    { seed: openWithApp, mail: true },
  ),
  committee(
    "setStatus",
    "an application that is not there",
    "officer",
    { id: "missing", status: "accepted" },
    { mail: true },
  ),
  committee(
    "setStatus",
    "a member is refused",
    "member",
    { id: "parity-app-member", status: "accepted" },
    { seed: openWithApp, mail: true },
  ),

  // setNotes
  committee(
    "setNotes",
    "sets the notes, trimmed",
    "officer",
    { id: "parity-app-member", officerNotes: "  call back  " },
    { seed: openWithApp },
  ),
  committee(
    "setNotes",
    "clears the notes with blank text",
    "officer",
    { id: "parity-app-member", officerNotes: "   " },
    { seed: openWithApp },
  ),
  committee("setNotes", "an application that is not there", "officer", {
    id: "missing",
    officerNotes: "x",
  }),
  committee(
    "setNotes",
    "notes of 4000 emoji",
    "officer",
    { id: "parity-app-member", officerNotes: "😀".repeat(4000) },
    { seed: openWithApp },
  ),
  committee(
    "setNotes",
    "notes of 4001 emoji are over the limit",
    "officer",
    { id: "parity-app-member", officerNotes: "😀".repeat(4001) },
    { seed: openWithApp },
  ),

  // exportCycle writes an audit row and a rate-limit token, so it is not read only
  committee("exportCycle", "the current cycle", "officer", undefined, {
    seed: openWithApp,
  }),
  committee(
    "exportCycle",
    "a named cycle with no applications",
    "officer",
    { cycle: current() },
    { seed: open },
  ),
  committee("exportCycle", "a member is refused", "member", undefined, {
    seed: openWithApp,
  }),

  // cycles
  committee("cycles", "an open cycle with its count", "officer", undefined, {
    ...query,
    seed: openWithApp,
  }),
  committee("cycles", "no cycles", "officer", undefined, query),
  committee("cycles", "a member is refused", "member", undefined, query),

  // openCycle
  committee("openCycle", "this semester, every committee", "officer", {
    closesAt: new Date(Date.now() + 14 * DAY),
  }),
  committee("openCycle", "the next semester, two committees", "officer", {
    semester: nextSemester(current()),
    closesAt: new Date(Date.now() + 14 * DAY),
    committees: ["website", "events"],
  }),
  committee("openCycle", "refuses a date in the past", "officer", {
    closesAt: new Date(Date.now() - DAY),
  }),
  committee(
    "openCycle",
    "refuses a semester officers cannot open yet",
    "officer",
    { semester: "spring-2099", closesAt: new Date(Date.now() + 14 * DAY) },
  ),
  committee("openCycle", "refuses an empty list of committees", "officer", {
    closesAt: new Date(Date.now() + 14 * DAY),
    committees: [],
  }),
  committee(
    "openCycle",
    "refuses a second cycle for a semester",
    "officer",
    { semester: current(), closesAt: new Date(Date.now() + 14 * DAY) },
    { seed: open },
  ),
  committee("openCycle", "a member is refused", "member", {
    closesAt: new Date(Date.now() + 14 * DAY),
  }),

  // setCycleCloses
  committee(
    "setCycleCloses",
    "closes it now",
    "officer",
    { id: current(), closesAt: new Date(Date.now() - 1000) },
    { seed: open },
  ),
  committee("setCycleCloses", "a cycle that is not there", "officer", {
    id: current(),
    closesAt: new Date(Date.now() + DAY),
  }),

  // setCycleCommittees
  committee(
    "setCycleCommittees",
    "two committees, in canonical order",
    "officer",
    { id: current(), committees: ["website", "treasury", "website"] },
    { seed: open },
  ),
  committee("setCycleCommittees", "a cycle that is not there", "officer", {
    id: current(),
    committees: ["events"],
  }),
  committee(
    "setCycleCommittees",
    "refuses an empty list",
    "officer",
    { id: current(), committees: [] },
    { seed: open },
  ),
];

const OFFICER = "parity-officer";

type PageSeed = { id: string; slug: string; title: string; at: string };

/** A `buzz_page` row, live or a draft again. */
const pageRow = (sql: SQL, p: PageSeed & { published: boolean }) =>
  sql`insert into public.buzz_page (id, slug, title, description, body, published, "createdById", "createdAt", "updatedAt")
      values (${p.id}, ${p.slug}, ${p.title}, 'About it', 'Body', ${p.published}, ${OFFICER}, ${p.at}::timestamptz, ${p.at}::timestamptz)`;

type VersionSeed = {
  id: string;
  pageId: string;
  number: number;
  slug: string;
  title: string;
  at: string;
  publishedAt?: string;
  supersededAt?: string;
  restoredFrom?: number;
};

const versionRow = (sql: SQL, v: VersionSeed) =>
  sql`insert into public.buzz_page_version (id, "pageId", number, slug, title, description, body, "restoredFrom", "createdById", "createdAt", "updatedAt", "publishedAt", "supersededAt")
      values (${v.id}, ${v.pageId}, ${v.number}, ${v.slug}, ${v.title}, 'About it', 'Body', ${v.restoredFrom ?? null}::int, ${OFFICER}, ${v.at}::timestamptz, ${v.at}::timestamptz, ${v.publishedAt ?? null}::timestamptz, ${v.supersededAt ?? null}::timestamptz)`;

const redirectRow = (sql: SQL, fromSlug: string, pageId: string) =>
  sql`insert into public.buzz_page_redirect ("fromSlug", "pageId", "createdAt") values (${fromSlug}, ${pageId}, '2026-02-02T00:00:00Z')`;

/**
 * Three pages and the banner. `page-a` is live with two published versions and
 * an open draft restored from the first; `page-b` is a page from before the
 * versions table, a draft again; `page-c` is live and its second version was
 * set aside by a restore. `old-kickoff` redirects to `page-a`.
 */
async function seedPages(sql: SQL) {
  await pageRow(sql, {
    id: "page-a",
    slug: "kickoff",
    title: "Kickoff",
    at: "2026-02-01T00:00:00Z",
    published: true,
  });
  await pageRow(sql, {
    id: "page-b",
    slug: "retreat",
    title: "Retreat",
    at: "2026-01-20T00:00:00Z",
    published: false,
  });
  await pageRow(sql, {
    id: "page-c",
    slug: "workshop",
    title: "Workshop",
    at: "2026-02-15T00:00:00Z",
    published: true,
  });
  await pageRow(sql, {
    id: "page-banner",
    slug: "site-banner",
    title: "Banner",
    at: "2026-03-01T00:00:00Z",
    published: true,
  });
  const a = { pageId: "page-a", slug: "kickoff" };
  await versionRow(sql, {
    ...a,
    id: "version-a1",
    number: 1,
    title: "Kickoff",
    at: "2026-01-10T00:00:00Z",
    publishedAt: "2026-01-10T00:00:00Z",
  });
  await versionRow(sql, {
    ...a,
    id: "version-a2",
    number: 2,
    title: "Kickoff",
    at: "2026-02-01T00:00:00Z",
    publishedAt: "2026-02-01T00:00:00Z",
  });
  await versionRow(sql, {
    ...a,
    id: "version-a3",
    number: 3,
    title: "Kickoff draft",
    at: "2026-03-01T00:00:00Z",
    restoredFrom: 1,
  });
  const c = { pageId: "page-c", slug: "workshop", title: "Workshop" };
  await versionRow(sql, {
    ...c,
    id: "version-c1",
    number: 1,
    at: "2026-02-15T00:00:00Z",
    publishedAt: "2026-02-15T00:00:00Z",
  });
  await versionRow(sql, {
    ...c,
    id: "version-c2",
    number: 2,
    at: "2026-02-20T00:00:00Z",
    supersededAt: "2026-02-21T00:00:00Z",
  });
  await redirectRow(sql, "old-kickoff", "page-a");
}

/** `page-a`'s open draft moves to another address. */
const seedMovedDraft = async (sql: SQL) => {
  await seedPages(sql);
  await sql`update public.buzz_page_version set slug = 'kickoff-2026' where id = 'version-a3'`;
};

/** A page taken down after it was live, with no draft open. */
const seedTakenDown = async (sql: SQL) => {
  await seedPages(sql);
  await sql`update public.buzz_page set published = false where id = 'page-c'`;
};

/** A draft whose address has since become a route of the site. */
const seedReservedDraft = async (sql: SQL) => {
  await seedPages(sql);
  await sql`update public.buzz_page_version set slug = 'about' where id = 'version-a3'`;
};

/** A draft whose address another page holds. */
const seedTakenDraft = async (sql: SQL) => {
  await seedPages(sql);
  await sql`update public.buzz_page_version set slug = 'retreat' where id = 'version-a3'`;
};

const draftText = {
  slug: "kickoff",
  title: "  Kickoff, revised ",
  description: " New words ",
  body: "New body",
};

/** The page router's cases: officers only, so a member and a caller with no session are refused. */
function pageCases(): Case[] {
  const officer = (path: string, name: string, rest: Partial<Case> = {}) =>
    call(path, name, { as: "officer", ...rest });
  const seeded = { seed: seedPages };
  const query = { ...seeded, readOnly: true };
  const refused = (path: string, input?: unknown) => [
    call(path, "a member is refused", { input, readOnly: true }),
    call(path, "no session cookie is refused", {
      as: "anonymous",
      input,
      readOnly: true,
    }),
  ];
  return [
    officer("page.list", "no pages", { readOnly: true }),
    officer(
      "page.list",
      "pages with and without drafts, and the banner",
      query,
    ),
    ...refused("page.list"),
    officer("page.byId", "a live page with an open draft", {
      ...query,
      input: { id: "page-a" },
    }),
    officer("page.byId", "a page from before the versions table", {
      ...query,
      input: { id: "page-b" },
    }),
    officer("page.byId", "the banner is not found", {
      ...query,
      input: { id: "page-banner" },
    }),
    officer("page.byId", "an unknown id is not found", {
      ...query,
      input: { id: "nope" },
    }),
    ...refused("page.byId", { id: "page-a" }),
    officer("page.versions", "a live, a published and an open version", {
      ...query,
      input: { id: "page-a" },
    }),
    officer("page.versions", "a version a restore set aside", {
      ...query,
      input: { id: "page-c" },
    }),
    officer("page.versions", "a page with no versions", {
      ...query,
      input: { id: "page-b" },
    }),
    officer("page.versions", "an unknown page has none", {
      ...query,
      input: { id: "nope" },
    }),
    ...refused("page.versions", { id: "page-a" }),

    officer("page.create", "starts a page as a draft", {
      input: {
        slug: "spring-kickoff",
        title: " Spring kickoff ",
        description: " ",
        body: "Hello",
      },
    }),
    officer("page.create", "a slug another page holds is a conflict", {
      ...seeded,
      input: { slug: "kickoff", title: "Kickoff", description: "", body: "" },
    }),
    // zod 4 counts the title, description and body in code points: an emoji
    // is 1, though JavaScript's `.length` says 2. Only what is accepted is
    // compared here: a page's refusal is a sentence in Go and a ZodError in
    // TypeScript on purpose (docs/go-backend.md), so the refusals one over
    // each limit are held by TestParseTextCountsCodePoints in `rpc/page`.
    officer("page.create", "a title of 200 emoji", {
      input: {
        slug: "emoji-title",
        title: ` ${"😀".repeat(200)} `,
        description: "",
        body: "",
      },
    }),
    officer("page.create", "a description of 300 emoji", {
      input: {
        slug: "emoji-description",
        title: "Emoji",
        description: "😀".repeat(300),
        body: "",
      },
    }),
    officer("page.create", "a body of 100000 emoji", {
      input: {
        slug: "emoji-body",
        title: "Emoji",
        description: "",
        body: "😀".repeat(100_000),
      },
    }),
    officer("page.saveDraft", "edits the open draft in place", {
      ...seeded,
      input: { id: "page-a", ...draftText },
    }),
    officer("page.saveDraft", "opens the next version after a publish", {
      ...seeded,
      input: { id: "page-c", ...draftText, slug: "workshop" },
    }),
    officer("page.saveDraft", "a page that was never live follows its draft", {
      ...seeded,
      input: { id: "page-b", ...draftText, slug: "retreat-2026" },
    }),
    officer("page.saveDraft", "a slug another page holds is a conflict", {
      ...seeded,
      input: { id: "page-a", ...draftText, slug: "retreat" },
    }),
    officer("page.saveDraft", "an unknown page is not found", {
      ...seeded,
      input: { id: "nope", ...draftText },
    }),
    officer("page.publish", "publishes the open draft", {
      ...seeded,
      input: { id: "page-a" },
    }),
    officer("page.publish", "a moved slug leaves a redirect", {
      seed: seedMovedDraft,
      input: { id: "page-a" },
    }),
    officer("page.publish", "republishes a page that was taken down", {
      seed: seedTakenDown,
      input: { id: "page-c" },
    }),
    officer("page.publish", "a live page with no draft has nothing new", {
      ...seeded,
      input: { id: "page-c" },
    }),
    officer("page.publish", "a draft at a reserved slug is refused", {
      seed: seedReservedDraft,
      input: { id: "page-a" },
    }),
    officer(
      "page.publish",
      "a draft at a slug another page holds is a conflict",
      {
        seed: seedTakenDraft,
        input: { id: "page-a" },
      },
    ),
    officer("page.unpublish", "takes a live page down", {
      ...seeded,
      input: { id: "page-a" },
    }),
    officer("page.unpublish", "a draft is already a draft", {
      ...seeded,
      input: { id: "page-b" },
    }),
    officer("page.restore", "copies an old version into a new draft", {
      ...seeded,
      input: { id: "page-a", number: 1 },
    }),
    officer("page.restore", "sets an open draft aside", {
      ...seeded,
      input: { id: "page-a", number: 2 },
    }),
    officer("page.restore", "an unknown version is not found", {
      ...seeded,
      input: { id: "page-a", number: 9 },
    }),
    officer("page.delete", "removes the page with its versions and redirects", {
      ...seeded,
      input: { id: "page-a" },
    }),
    officer("page.delete", "an unknown page is not found", {
      ...seeded,
      input: { id: "nope" },
    }),
  ];
}

export const CASES: Case[] = [
  whoamiAs("member", "a member"),
  whoamiAs("officer", "an officer"),
  whoamiAs("superAdmin", "a super admin"),
  whoamiAs("nameless", "a member with no name"),
  whoamiAs("anonymous", "no session cookie is refused"),
  whoamiAs("unknown", "an unknown session token is refused"),
  whoamiAs("expired", "an expired session is refused"),

  // P7. `resume.upload`, `resume.download` and `resume.downloadMember` are the
  // route handlers' calls and have no tRPC procedure to run on the TypeScript
  // side; their cases come with the routes' move behind the facade.
  call("notification.mine", "a member who never saved a choice", {
    readOnly: true,
  }),
  call("notification.mine", "a saved choice", {
    readOnly: true,
    seed: savedPreferences,
  }),
  call("notification.mine", "no session cookie is refused", {
    as: "anonymous",
    readOnly: true,
  }),
  call("notification.save", "a first save", {
    input: { eventEmails: false, electionEmails: true },
  }),
  call("notification.save", "replaces a saved choice", {
    input: { eventEmails: true, electionEmails: false },
    seed: savedPreferences,
  }),
  call("notification.save", "a missing switch is refused", {
    input: { eventEmails: true },
  }),
  call("notification.save", "no session cookie is refused", {
    as: "anonymous",
    input: { eventEmails: true, electionEmails: true },
  }),
  call("resume.mine", "a member with no resume", { readOnly: true }),
  call("resume.mine", "a member with a resume", {
    readOnly: true,
    seed: savedResume,
  }),
  call("resume.mine", "no session cookie is refused", {
    as: "anonymous",
    readOnly: true,
  }),
  call("resume.remove", "deletes the member's resume", { seed: savedResume }),
  call("resume.remove", "a member with no resume is not found"),
  call("resume.remove", "no session cookie is refused", { as: "anonymous" }),
  // P14. `member.exportRoster` writes an audit row and a rate-limit token, so
  // it is never in SHADOW, and its cases are not readOnly.
  call("member.list", "the roster, by points", {
    as: "officer",
    readOnly: true,
    seed: attendance,
    input: {},
  }),
  call("member.list", "a search, by name, a page in", {
    as: "officer",
    readOnly: true,
    seed: attendance,
    input: { search: " 100% ", sort: "name", limit: 1, offset: 0 },
  }),
  call("member.list", "by the most recent check-in", {
    as: "officer",
    readOnly: true,
    seed: attendance,
    input: { sort: "recent", limit: 3, offset: 1 },
  }),
  call("member.list", "a member is refused", { readOnly: true }),
  call("member.list", "no session cookie is refused", {
    as: "anonymous",
    readOnly: true,
  }),
  call("member.list", "a page size past 100 is refused", {
    as: "officer",
    readOnly: true,
    input: { limit: 101 },
  }),
  call("member.list", "a search past 100 characters is refused", {
    as: "officer",
    readOnly: true,
    input: { search: "a".repeat(101) },
  }),
  // zod 4 counts code points, so 100 emoji are 100 characters (200 UTF-16 units).
  call("member.list", "100 emoji in the search are at the limit", {
    as: "officer",
    readOnly: true,
    input: { search: "😀".repeat(100) },
  }),
  call("member.list", "101 emoji in the search are past it", {
    as: "officer",
    readOnly: true,
    input: { search: "😀".repeat(101) },
  }),
  call("member.metrics", "bands the roster on the floors it is sent", {
    as: "officer",
    readOnly: true,
    seed: attendance,
    input: { tiers: [25, 0, 5] },
  }),
  call("member.metrics", "a super admin is admitted", {
    as: "superAdmin",
    readOnly: true,
    input: { tiers: [0] },
  }),
  call("member.metrics", "a member is refused", {
    readOnly: true,
    input: { tiers: [0] },
  }),
  call("member.byId", "a member's card", {
    as: "officer",
    readOnly: true,
    seed: attendance,
    input: { id: MEMBER },
  }),
  call("member.byId", "a member who never came", {
    as: "officer",
    readOnly: true,
    seed: attendance,
    input: { id: "parity-bob" },
  }),
  call("member.byId", "an unknown id is not found", {
    as: "officer",
    readOnly: true,
    input: { id: "nobody" },
  }),
  call("member.byId", "a member is refused", {
    readOnly: true,
    input: { id: MEMBER },
  }),
  call("member.leaderboard", "all time, as a member on it", {
    readOnly: true,
    seed: attendance,
    input: { period: "all", limit: 2 },
  }),
  call("member.leaderboard", "this semester, a viewer below the cut", {
    as: "nameless",
    readOnly: true,
    seed: attendance,
    input: { period: "semester", limit: 1 },
  }),
  call("member.leaderboard", "this school year, a hidden name", {
    readOnly: true,
    seed: hiddenName,
    input: { period: "year" },
  }),
  call("member.leaderboard", "no session cookie is refused", {
    as: "anonymous",
    readOnly: true,
    input: {},
  }),
  call("member.profile", "nothing saved", { readOnly: true }),
  call("member.profile", "a saved year", { readOnly: true, seed: withProfile }),
  call("member.profile", "no session cookie is refused", {
    as: "anonymous",
    readOnly: true,
  }),
  call("member.graduationYears", "the years of the members listed", {
    as: "officer",
    readOnly: true,
    seed: withProfile,
    input: { userIds: [MEMBER, "parity-alice", "parity-bob", "nobody"] },
  }),
  call("member.graduationYears", "an empty list", {
    as: "officer",
    readOnly: true,
    input: { userIds: [] },
  }),
  call("member.graduationYears", "a member is refused", {
    readOnly: true,
    input: { userIds: [MEMBER] },
  }),
  call("member.leaderboardPreference", "nothing saved", { readOnly: true }),
  call("member.leaderboardPreference", "a hidden name", {
    readOnly: true,
    seed: hiddenName,
  }),
  call("member.exportRoster", "the roster, an audit row and a token", {
    as: "officer",
    seed: attendance,
    input: { search: "parity" },
  }),
  call("member.exportRoster", "no search", {
    as: "officer",
    seed: attendance,
    input: {},
  }),
  call("member.exportRoster", "a search past 100 characters is refused", {
    as: "officer",
    input: { search: "a".repeat(101) },
  }),
  call("member.exportRoster", "100 emoji in the search are at the limit", {
    as: "officer",
    input: { search: "😀".repeat(100) },
  }),
  call("member.exportRoster", "a member is refused", { input: {} }),
  call("member.revokeSessions", "drops every session of a member", {
    as: "officer",
    seed: withSessions,
    input: { userId: TARGET },
  }),
  call("member.revokeSessions", "a member with no sessions is still logged", {
    as: "officer",
    seed: people,
    input: { userId: TARGET },
  }),
  call("member.revokeSessions", "an id that matches no one drops none", {
    as: "officer",
    input: { userId: "nobody" },
  }),
  call("member.revokeSessions", "an officer is refused a super admin", {
    as: "officer",
    input: { userId: SUPER },
  }),
  call("member.revokeSessions", "a super admin may revoke an officer", {
    as: "superAdmin",
    input: { userId: OFFICER },
  }),
  call("member.revokeSessions", "a member is refused", {
    input: { userId: TARGET },
  }),
  call("member.setRole", "promotes a member, with an audit row", {
    as: "superAdmin",
    seed: people,
    input: { userId: TARGET, role: "ADMIN" },
  }),
  call("member.setRole", "the role someone has changes nothing", {
    as: "superAdmin",
    seed: people,
    input: { userId: TARGET, role: "MEMBER" },
  }),
  call("member.setRole", "a super admin cannot demote themself", {
    as: "superAdmin",
    input: { userId: SUPER, role: "ADMIN" },
  }),
  call("member.setRole", "an unknown member is not found", {
    as: "superAdmin",
    input: { userId: "nobody", role: "ADMIN" },
  }),
  call("member.setRole", "an officer is refused", {
    as: "officer",
    seed: people,
    input: { userId: TARGET, role: "ADMIN" },
  }),
  call("member.setRole", "a member is refused", {
    seed: people,
    input: { userId: TARGET, role: "ADMIN" },
  }),
  call("member.setProfile", "a first save", {
    input: { graduationYear: 2028 },
  }),
  call("member.setProfile", "replaces and clears a saved year", {
    seed: withProfile,
    input: { graduationYear: null },
  }),
  call("member.setProfile", "a year outside 2000 to 2100 is refused", {
    input: { graduationYear: 1999 },
  }),
  call("member.setProfile", "no session cookie is refused", {
    as: "anonymous",
    input: { graduationYear: 2028 },
  }),
  call("member.setGraduationYear", "an officer's correction, logged", {
    as: "officer",
    seed: withProfile,
    input: { userId: "parity-alice", graduationYear: 2030 },
  }),
  call("member.setGraduationYear", "the year a member has changes nothing", {
    as: "officer",
    seed: withProfile,
    input: { userId: "parity-alice", graduationYear: 2027 },
  }),
  call("member.setGraduationYear", "a member with no profile row", {
    as: "officer",
    seed: people,
    input: { userId: TARGET, graduationYear: null },
  }),
  call("member.setGraduationYear", "an unknown member is not found", {
    as: "officer",
    input: { userId: "nobody", graduationYear: 2028 },
  }),
  call("member.setGraduationYear", "a member is refused", {
    seed: people,
    input: { userId: TARGET, graduationYear: 2028 },
  }),
  call("member.setLeaderboardPreference", "hides a name", {
    input: { hideName: true },
  }),
  call("member.setLeaderboardPreference", "shows it again", {
    seed: hiddenName,
    input: { hideName: false },
  }),
  call("member.setLeaderboardPreference", "a missing switch is refused", {
    input: {},
  }),
  call("member.setLeaderboardPreference", "no session cookie is refused", {
    as: "anonymous",
    input: { hideName: true },
  }),
  ...COMMITTEE,

  // P11. `page.uploadImage` is the page-image route's write and has no tRPC
  // procedure to run on the TypeScript side; its case comes with the route's
  // move behind the facade.
  ...pageCases(),
  ...announcementHeadshot,
  ...election,
  ...electionOfficer,
  ...mentorship,
  ...mentorshipOfficer,
  ...eventReads,
  ...eventWrites,
  ...eventMember,
  ...AUDIT_CASES,
  ...CHAPTER_CASES,
];
