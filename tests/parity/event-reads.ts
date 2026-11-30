import type { SQL } from "bun";

import { checkInCodeFor } from "../../packages/api/src/check-in-code";
import type { Case, Who } from "./harness";

/**
 * The parity cases of the `event` reads. The queries are `readOnly`, as a
 * shadowed one must be. `event.peek` and `event.exportAttendance` write (a
 * rate-limit token, an audit row), so they are not shadowed and their cases are
 * not `readOnly`: the harness compares the rows they leave, `buzz_rate_limit`
 * and `buzz_audit_log` among them.
 *
 * Every instant in the seed is the transaction's `now()` cut to the millisecond,
 * as a JavaScript Date writes it, plus or minus an interval: the harness runs
 * the two sides a moment apart and masks instants in what it compares, so only
 * the order of events and where each stands against the clock must hold. No two
 * events of a list share a start, so no order is left to chance.
 */

const MS = "date_trunc('milliseconds', now())";

/**
 * Six events and who is at them. `past` was three days ago (a talk with two
 * check-ins), `open` an hour ago, `off` an hour and a half ago with its door
 * switched off, `hidden` is archived, `soon` is tomorrow with two seats (taken
 * by the member and the officer, with `nameless` and a waiter in line, and a
 * place in line of the officer that a seat they hold left behind: it is not a
 * place, not counted in the places behind it and not on the roster of those
 * waiting) and `later` is in ten days. `soon` and `later` are a weekly series.
 */
const SEED = `
insert into public.buzz_user (id, name, email, role)
  values ('parity-waiter', 'Parity Waiter', 'waiter@parity.test', 'MEMBER');
insert into public.buzz_event (id, title, description, location, "startsAt", "pointsValue", "checkInCode", "checkInEnabled", "maxCheckIns", "archivedAt", "createdById") values
  ('parity-e-past', 'Past talk', 'A talk', 'CULC', ${MS} - interval '3 days', 10, 'PAST2345', true, null, null, 'parity-officer'),
  ('parity-e-open', 'Open GBM', null, null, ${MS} - interval '1 hour', 12, 'OPEN2345', true, null, null, 'parity-officer'),
  ('parity-e-off', 'Closed door', null, 'Klaus 1456', ${MS} - interval '90 minutes', 5, 'OFFF2345', false, null, null, 'parity-officer'),
  ('parity-e-hidden', 'Archived', null, null, ${MS} - interval '2 hours', 10, 'HIDE2345', true, null, ${MS}, 'parity-officer'),
  ('parity-e-soon', 'Dinner', 'Dinner', 'Tech Green', ${MS} + interval '1 day', 10, 'SOON2345', true, 2, null, 'parity-officer'),
  ('parity-e-later', 'Later', null, null, ${MS} + interval '10 days', 10, 'LATE2345', true, null, null, 'parity-officer');
insert into public.buzz_event_check_in ("eventId", "userId", method, "pointsEarned", "checkedInAt") values
  ('parity-e-past', 'parity-member', 'code', 10, ${MS} - interval '70 hours'),
  ('parity-e-past', 'parity-nameless', 'manual', 5, ${MS} - interval '69 hours'),
  ('parity-e-open', 'parity-member', 'code', 12, ${MS} - interval '30 minutes'),
  ('parity-e-hidden', 'parity-member', 'code', 10, ${MS} - interval '90 minutes');
insert into public.buzz_event_rsvp ("eventId", "userId", "createdAt") values
  ('parity-e-soon', 'parity-member', ${MS} - interval '3 hours'),
  ('parity-e-soon', 'parity-officer', ${MS} - interval '2 hours'),
  ('parity-e-later', 'parity-member', ${MS} - interval '1 hour');
insert into public.buzz_event_waitlist ("eventId", "userId", "createdAt") values
  ('parity-e-soon', 'parity-officer', ${MS} - interval '2 hours'),
  ('parity-e-soon', 'parity-nameless', ${MS} - interval '90 minutes'),
  ('parity-e-soon', 'parity-waiter', ${MS} - interval '60 minutes');
insert into public.buzz_event_series_member ("eventId", "seriesId", cadence, "position") values
  ('parity-e-soon', 'parity-series', 'weekly', 0),
  ('parity-e-later', 'parity-series', 'weekly', 1);
insert into public.buzz_points_ledger ("userId", delta, reason, source, "eventId") values
  ('parity-member', 10, 'Past talk', 'check_in', 'parity-e-past'),
  ('parity-member', 12, 'Open GBM', 'check_in', 'parity-e-open'),
  ('parity-nameless', 5, 'Past talk', 'manual_check_in', 'parity-e-past'),
  ('parity-nameless', -5, 'Past talk', 'check_in_removed', 'parity-e-past');
`;

const seed = async (sql: SQL) => {
  await sql.unsafe(SEED);
};

const ALL = [
  "parity-e-past",
  "parity-e-open",
  "parity-e-off",
  "parity-e-hidden",
  "parity-e-soon",
  "parity-e-later",
  "parity-no-such-event",
];

/** A query: `readOnly`, on the seeded events. */
const query = (path: string, as: Who, name: string, input?: unknown): Case => ({
  name: `${path}: ${name}`,
  path,
  as,
  input,
  readOnly: true,
  seed,
});

/** A query on an empty database. */
const bare = (path: string, as: Who, name: string, input?: unknown): Case => ({
  name: `${path}: ${name}`,
  path,
  as,
  input,
  readOnly: true,
});

/** A call that takes a rate-limit token or writes a row, so it is not `readOnly`. */
const writing = (
  path: string,
  as: Who,
  name: string,
  input?: unknown,
): Case => ({ name: `${path}: ${name}`, path, as, input, seed });

/**
 * `event.peek` with the code `code()` returns. The code changes every 30
 * seconds, so it is read when a side makes its call, through a getter: spreading
 * this case anywhere would freeze it.
 */
const peek = (name: string, as: Who, code: () => string): Case => ({
  name: `event.peek: ${name}`,
  path: "event.peek",
  as,
  seed,
  get input() {
    return { code: code() };
  },
});

/** The code on the projector for an event right now. */
const live = (id: string, checkInCode: string) => () =>
  checkInCodeFor({ id, checkInCode }, Date.now());

const OPEN = live("parity-e-open", "OPEN2345");

/** A code as a member types it: lower case, with spaces and dashes. */
const typed = () => {
  const code = OPEN();
  return `${code.slice(0, 4)}-${code.slice(4, 8)} ${code.slice(8, 12)}-${code.slice(12)}`.toLowerCase();
};

export const CASES: Case[] = [
  query("event.listAll", "officer", "every event, newest start first", {}),
  query("event.listAll", "officer", "a page", { limit: 2, offset: 1 }),
  query("event.listAll", "officer", "the last page", { limit: 4, offset: 5 }),
  bare("event.listAll", "officer", "no events", {}),
  query("event.listAll", "officer", "a limit of 0", { limit: 0 }),
  query("event.listAll", "officer", "a limit over 200", { limit: 201 }),
  query("event.listAll", "officer", "a negative offset", { offset: -1 }),
  query("event.listAll", "superAdmin", "a super admin", {}),
  query("event.listAll", "member", "a member is refused", {}),
  query("event.listAll", "anonymous", "no session is refused", {}),

  query("event.getById", "officer", "a past talk and its door list", {
    id: "parity-e-past",
  }),
  query("event.getById", "officer", "a page of the door list", {
    id: "parity-e-past",
    limit: 1,
    offset: 1,
  }),
  query("event.getById", "officer", "RSVPs, the waitlist and the series", {
    id: "parity-e-soon",
  }),
  query("event.getById", "officer", "the second of a series", {
    id: "parity-e-later",
  }),
  query("event.getById", "officer", "a door switched off", {
    id: "parity-e-off",
  }),
  query("event.getById", "officer", "an archived event", {
    id: "parity-e-hidden",
  }),
  query("event.getById", "officer", "an event that does not exist", {
    id: "parity-no-such-event",
  }),
  query("event.getById", "officer", "no id", { id: "" }),
  query("event.getById", "officer", "a limit over 500", {
    id: "parity-e-past",
    limit: 501,
  }),
  query("event.getById", "member", "a member is refused", {
    id: "parity-e-past",
  }),
  query("event.getById", "anonymous", "no session is refused", {
    id: "parity-e-past",
  }),

  writing("event.exportAttendance", "officer", "a past talk", {
    id: "parity-e-past",
  }),
  writing("event.exportAttendance", "officer", "an event nobody attended", {
    id: "parity-e-later",
  }),
  writing("event.exportAttendance", "superAdmin", "a super admin", {
    id: "parity-e-open",
  }),
  writing("event.exportAttendance", "officer", "an event that does not exist", {
    id: "parity-no-such-event",
  }),
  writing("event.exportAttendance", "officer", "no id", { id: "" }),
  writing("event.exportAttendance", "member", "a member is refused", {
    id: "parity-e-past",
  }),
  writing("event.exportAttendance", "anonymous", "no session is refused", {
    id: "parity-e-past",
  }),

  query("event.myEvents", "member", "two counted, one archived"),
  query("event.myEvents", "nameless", "a manual check-in"),
  query("event.myEvents", "officer", "has been to nothing"),
  query("event.myEvents", "anonymous", "no session is refused"),

  query("event.myStats", "member", "totals and the first check-in"),
  query("event.myStats", "nameless", "a manual check-in"),
  query("event.myStats", "officer", "has been to nothing"),
  query("event.myStats", "anonymous", "no session is refused"),

  query("event.myRsvps", "member", "the events they are going to", {
    eventIds: ALL,
  }),
  query("event.myRsvps", "member", "only the ids asked about", {
    eventIds: ["parity-e-later", "parity-e-past"],
  }),
  query("event.myRsvps", "nameless", "a waiter is not going", {
    eventIds: ALL,
  }),
  query("event.myRsvps", "member", "no ids", { eventIds: [] }),
  query("event.myRsvps", "member", "an id nobody has", {
    eventIds: ["parity-no-such-event"],
  }),
  query("event.myRsvps", "member", "101 ids", {
    eventIds: Array.from({ length: 101 }, (_, i) => `parity-id-${i}`),
  }),
  query("event.myRsvps", "member", "an empty id", { eventIds: [""] }),
  query("event.myRsvps", "member", "an id of 256 characters", {
    eventIds: ["x".repeat(256)],
  }),
  query("event.myRsvps", "anonymous", "no session is refused", {
    eventIds: ["parity-e-soon"],
  }),

  query("event.rsvpState", "member", "going to two events", {
    eventIds: ALL,
  }),
  query("event.rsvpState", "officer", "going, with a seat", {
    eventIds: ["parity-e-soon", "parity-e-later"],
  }),
  query("event.rsvpState", "nameless", "first in line", { eventIds: ALL }),
  query("event.rsvpState", "superAdmin", "no seat and a full event", {
    eventIds: ALL,
  }),
  query("event.rsvpState", "member", "no ids", { eventIds: [] }),
  query("event.rsvpState", "member", "101 ids", {
    eventIds: Array.from({ length: 101 }, (_, i) => `parity-id-${i}`),
  }),
  query("event.rsvpState", "anonymous", "no session is refused", {
    eventIds: ["parity-e-soon"],
  }),

  query("event.upcoming", "member", "attended one, going to two"),
  query("event.upcoming", "nameless", "first in line for a full event"),
  query("event.upcoming", "superAdmin", "a full event is full"),
  query("event.upcoming", "officer", "going, with a seat"),
  bare("event.upcoming", "member", "no events"),
  query("event.upcoming", "anonymous", "no session is refused"),

  query("event.home", "member", "attended, upcoming and the semester"),
  query("event.home", "nameless", "a check-in taken back"),
  query("event.home", "superAdmin", "a new member"),
  query("event.home", "officer", "going, with a seat"),
  bare("event.home", "member", "no events"),
  query("event.home", "anonymous", "no session is refused"),

  peek("a live code for an open event", "member", OPEN),
  peek(
    "the code of an event that has not opened",
    "member",
    live("parity-e-soon", "SOON2345"),
  ),
  peek(
    "the code of an event with its door switched off",
    "officer",
    live("parity-e-off", "OFFF2345"),
  ),
  peek(
    "the code of an archived event",
    "member",
    live("parity-e-hidden", "HIDE2345"),
  ),
  peek("the code of a past event", "member", live("parity-e-past", "PAST2345")),
  peek("typed in lower case with spaces and dashes", "nameless", typed),
  peek("the stored key alone", "member", () => "OPEN2345"),
  peek("a guess at the MAC", "member", () => "OPEN234522222222"),
  peek("another event's MAC", "member", live("parity-e-soon", "OPEN2345")),
  peek("a key nobody holds", "member", () => "ZZZZ2345ZZZZ2345"),
  peek("three characters", "member", () => "abc"),
  peek("33 characters", "member", () => "a".repeat(33)),
  // zod 4 counts a code's length in code points: an emoji is 1, though
  // JavaScript's `.length` says 2.
  peek("three emoji are too short, though 6 UTF-16 units", "member", () =>
    "😀".repeat(3),
  ),
  peek("four emoji are long enough, and no code", "member", () =>
    "😀".repeat(4),
  ),
  peek("32 emoji are not too long, though 64 UTF-16 units", "member", () =>
    "😀".repeat(32),
  ),
  peek("33 emoji are too long", "member", () => "😀".repeat(33)),
  peek("anonymous", "anonymous", OPEN),
];
