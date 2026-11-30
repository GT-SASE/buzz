import type { SQL } from "bun";

import type { Case } from "../harness";
import { at, DAY, viaRouterAt } from "./clock";

/**
 * `chapter.*` from P8. Each case seeds a chapter around `PARITY_NOW`, the
 * instant both sides read as now, so a figure that depends on the clock has one
 * answer. Every procedure is a query: all of them are `readOnly`.
 */

type Event = {
  id: string;
  startsAt: string;
  /** 0 points, check-in never opened: a campus listing. */
  campus?: boolean;
  /** Check-in turned off, points kept. */
  closed?: boolean;
  archived?: boolean;
  location?: string;
  max?: number;
  /** The `currentCheckIns` column, which no figure may read. */
  current?: number;
};

const event = (e: Event) =>
  `('${e.id}', 'title ${e.id}', '${e.startsAt}', ${e.location ? `'${e.location}'` : "null"}, ${e.campus ? 0 : 10}, substr(md5('${e.id}'), 1, 8), ${e.campus || e.closed ? "false" : "true"}, ${e.max ?? "null"}, ${e.current ?? 0}, ${e.archived ? `'${e.startsAt}'` : "null"}, 'parity-officer')`;

const EVENTS: Event[] = [
  { id: "p1", startsAt: at(-3 * DAY), current: 99 },
  { id: "p2", startsAt: at(-10 * DAY) },
  { id: "p3", startsAt: at(-45 * DAY) },
  { id: "p4", startsAt: at(-100 * DAY) },
  { id: "before-the-school-year", startsAt: "2025-06-01T15:00:00.000Z" },
  { id: "campus-empty", startsAt: at(-5 * DAY), campus: true },
  { id: "campus-attended", startsAt: at(-6 * DAY), campus: true },
  { id: "closed", startsAt: at(-8 * DAY), closed: true },
  { id: "archived-past", startsAt: at(-2 * DAY), archived: true },
  { id: "just-past", startsAt: at(-1) },
  { id: "now", startsAt: at(0) },
  { id: "up1", startsAt: at(2 * DAY), location: "Klaus 1116", max: 40 },
  { id: "up2", startsAt: at(9 * DAY), closed: true },
  { id: "archived-up", startsAt: at(DAY), archived: true },
];

/** Who came to what: a member is a first-timer at their earliest live event. */
const CHECK_INS: [event: string, ago: number, ...members: string[]][] = [
  ["p4", 100 * DAY, "c1"],
  ["p3", 45 * DAY, "c1", "c2"],
  ["p2", 10 * DAY, "c1", "c2", "c3"],
  ["p1", 3 * DAY, "c1", "c2", "c3", "c4"],
  ["campus-attended", 6 * DAY, "c1"],
  ["closed", 8 * DAY, "c3"],
  ["before-the-school-year", 300 * DAY, "c2"],
  // c4 came to an archived event first: it must not make them "returning".
  ["archived-past", 2 * DAY, "c4", "c1"],
  ["just-past", 1, "c2"],
];

async function seedChapter(sql: SQL) {
  const members = ["c1", "c2", "c3", "c4"]
    .map((id) => `('${id}', '${id}', '${id}@parity.test', 'MEMBER')`)
    .join(", ");
  const checkIns = CHECK_INS.flatMap(([id, ago, ...who]) =>
    who.map(
      (m) =>
        `('${id}', '${m}', 10, '${new Date(
          new Date(at(0)).getTime() - ago,
        ).toISOString()}')`,
    ),
  ).join(", ");
  await sql.unsafe(`
    insert into public.buzz_user (id, name, email, role) values ${members};
    insert into public.buzz_event (id, title, "startsAt", location, "pointsValue", "checkInCode", "checkInEnabled", "maxCheckIns", "currentCheckIns", "archivedAt", "createdById")
      values ${EVENTS.map(event).join(", ")};
    insert into public.buzz_event_check_in ("eventId", "userId", "pointsEarned", "checkedInAt") values ${checkIns};
    insert into public.buzz_event_rsvp ("eventId", "userId") values ('up1', 'c1'), ('up1', 'c2'), ('up2', 'c3'), ('archived-up', 'c4');
  `);
}

type Period = "30d" | "90d" | "semester" | "all";
const PERIODS: Period[] = ["30d", "90d", "semester", "all"];

const query = (path: string, name: string, rest: Partial<Case> = {}): Case => ({
  name: `${path}: ${name}`,
  path,
  as: "officer",
  readOnly: true,
  ts: viaRouterAt(path),
  ...rest,
});

const refused = (path: string): Case[] => [
  query(path, "a member is refused", { as: "member" }),
  query(path, "no session cookie is refused", { as: "anonymous" }),
];

export const CHAPTER_CASES: Case[] = [
  query("chapter.overview", "an empty chapter"),
  query("chapter.overview", "the dashboard's totals and next event", {
    seed: seedChapter,
  }),
  query("chapter.overview", "nothing upcoming", {
    seed: async (sql) => {
      await seedChapter(sql);
      await sql.unsafe(
        `update public.buzz_event set "archivedAt" = "startsAt" where "startsAt" >= '${at(0)}'`,
      );
    },
  }),
  ...refused("chapter.overview"),

  query("chapter.attendance", "an empty chapter", { input: { period: "all" } }),
  query("chapter.attendance", "the default period is the school year", {
    seed: seedChapter,
    input: {},
  }),
  ...PERIODS.map((period) =>
    query("chapter.attendance", `period ${period}`, {
      seed: seedChapter,
      input: { period },
    }),
  ),
  ...refused("chapter.attendance"),
  query("chapter.attendance", "an unknown period is refused", {
    input: { period: "weekly" },
  }),

  query("chapter.turnout", "an empty chapter", { input: { period: "all" } }),
  query("chapter.turnout", "the default period is the school year", {
    seed: seedChapter,
    input: {},
  }),
  ...PERIODS.map((period) =>
    query("chapter.turnout", `period ${period}`, {
      seed: seedChapter,
      input: { period },
    }),
  ),
  ...refused("chapter.turnout"),
  query("chapter.turnout", "an unknown period is refused", {
    input: { period: "weekly" },
  }),
];
