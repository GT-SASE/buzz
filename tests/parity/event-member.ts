import type { SQL } from "bun";

import { checkInCodeFor } from "../../packages/api/src/check-in-code";
import type { Case, Who } from "./harness";

/**
 * The parity cases of the member's `event` writes: `checkIn`, `rsvp` and
 * `cancelRsvp`. Every one writes (a check-in, a seat or a place in line, a ledger
 * row, a rate-limit token), so none is `readOnly` and none can be in `SHADOW`:
 * the harness compares the rows each side leaves, the points ledger and the
 * rate-limit rows among them, as well as what each answered. It also holds the
 * RSVP and waitlist rows of both sides to a whole millisecond, which is what a
 * JavaScript Date writes and what a TypeScript waitlist counts a place by.
 *
 * Neither side has a mail account here, so the calendar entry an RSVP sends is
 * `invited: false` on both, and a promoted member's notice counts as not sent.
 *
 * The code of a check-in changes every 30 seconds, so a case reads it through a
 * getter when a side makes its call: spreading a `scan` case anywhere would
 * freeze it.
 */

const MS = "date_trunc('milliseconds', now())";

/**
 * The events and who is at them. Doors: `m-open` is an hour into its start with no
 * seats limit, `m-seats` has one seat and no one in it, `m-full` has one seat and
 * the waiter in it, `m-twice` has the member checked in, `m-off` has its door
 * switched off, `m-hidden` is archived, `m-past` was three days ago and `m-early`
 * starts in five hours.
 *
 * Seats: `r-open` is open to anyone, `r-has` has the member's RSVP, `r-room` has
 * two seats and one is taken, `r-full` has two seats, both taken, with the
 * nameless member in line, `r-line` has one seat, the member's, with the nameless
 * member and the waiter in line, `r-free` has no limit left but still has a line
 * (its limit was lifted), `r-begun` has started with the member's seat and the
 * nameless member in line, and `r-hidden` is archived with the member's RSVP.
 *
 * Seats free while members wait (an event that was cancelled and restored, or
 * moved, ends up so): `r-gap` has two free seats and two members in line, `r-stuck`
 * has seats for the line and one more, `r-head` has one seat free for the two in
 * line, `r-stale` is full, the officer's place in line is left over from a seat
 * the officer holds and is ahead of the nameless member's, and `r-stale2` has a
 * free seat and only a left-over place in line, the nameless member's.
 */
const SEED = `
insert into public.buzz_user (id, name, email, role) values
  ('parity-waiter', 'Parity Waiter', 'waiter@parity.test', 'MEMBER'),
  ('parity-waiter-2', 'Parity Waiter 2', 'waiter2@parity.test', 'MEMBER');
insert into public.buzz_event (id, title, description, location, "startsAt", "pointsValue", "checkInCode", "checkInEnabled", "maxCheckIns", "currentCheckIns", "archivedAt", "createdById") values
  ('m-open', 'Open GBM', null, null, ${MS} - interval '1 hour', 12, 'OPEN2345', true, null, 0, null, 'parity-officer'),
  ('m-seats', 'One seat', null, 'Klaus 1456', ${MS} - interval '30 minutes', 8, 'SEAT2345', true, 1, 0, null, 'parity-officer'),
  ('m-full', 'Full', null, null, ${MS} - interval '10 minutes', 6, 'FULL2345', true, 1, 1, null, 'parity-officer'),
  ('m-twice', 'Twice', null, null, ${MS} - interval '2 hours', 5, 'TWIC2345', true, null, 0, null, 'parity-officer'),
  ('m-off', 'Closed door', null, null, ${MS} - interval '90 minutes', 5, 'OFFF2345', false, null, 0, null, 'parity-officer'),
  ('m-hidden', 'Archived', null, null, ${MS} - interval '1 hour', 10, 'HIDE2345', true, null, 0, ${MS}, 'parity-officer'),
  ('m-past', 'Past talk', 'A talk', 'CULC', ${MS} - interval '3 days', 10, 'PAST2345', true, null, 0, null, 'parity-officer'),
  ('m-early', 'Later today', null, null, ${MS} + interval '5 hours', 10, 'EARL2345', true, null, 0, null, 'parity-officer'),
  ('r-open', 'Open to anyone', 'Come', 'Tech Green', ${MS} + interval '2 days', 10, 'ROPN2345', true, null, 0, null, 'parity-officer'),
  ('r-has', 'Has an RSVP', null, null, ${MS} + interval '2 days', 10, 'RHAS2345', true, null, 0, null, 'parity-officer'),
  ('r-room', 'Room for one', null, null, ${MS} + interval '2 days', 10, 'RROM2345', true, 2, 0, null, 'parity-officer'),
  ('r-full', 'Full', null, null, ${MS} + interval '2 days', 10, 'RFUL2345', true, 2, 0, null, 'parity-officer'),
  ('r-line', 'A line', null, null, ${MS} + interval '2 days', 10, 'RLIN2345', true, 1, 0, null, 'parity-officer'),
  ('r-free', 'Limit lifted', null, null, ${MS} + interval '2 days', 10, 'RFRE2345', true, null, 0, null, 'parity-officer'),
  ('r-begun', 'Begun', null, null, ${MS} - interval '1 hour', 10, 'RBEG2345', true, 1, 0, null, 'parity-officer'),
  ('r-hidden', 'Cancelled', null, null, ${MS} + interval '2 days', 10, 'RHID2345', true, null, 0, ${MS}, 'parity-officer'),
  ('r-gap', 'A free seat, a line', null, null, ${MS} + interval '2 days', 10, 'RGAP2345', true, 3, 0, null, 'parity-officer'),
  ('r-self', 'Waiting alone', null, null, ${MS} + interval '2 days', 10, 'RSEL2345', true, 2, 0, null, 'parity-officer'),
  ('r-stuck', 'Seats left for all', null, null, ${MS} + interval '2 days', 10, 'RSTU2345', true, 4, 0, null, 'parity-officer'),
  ('r-head', 'The head of the line', null, null, ${MS} + interval '2 days', 10, 'RHED2345', true, 2, 0, null, 'parity-officer'),
  ('r-stale', 'A stale place in line', null, null, ${MS} + interval '2 days', 10, 'RSTA2345', true, 2, 0, null, 'parity-officer'),
  ('r-stale2', 'Only a stale place', null, null, ${MS} + interval '2 days', 10, 'RSTB2345', true, 3, 0, null, 'parity-officer');
insert into public.buzz_event_check_in ("eventId", "userId", method, "pointsEarned", "checkedInAt") values
  ('m-full', 'parity-waiter', 'code', 6, ${MS} - interval '5 minutes'),
  ('m-twice', 'parity-member', 'code', 5, ${MS} - interval '1 hour');
insert into public.buzz_points_ledger ("userId", delta, reason, source, "eventId") values
  ('parity-waiter', 6, 'Checked in: Full', 'check_in', 'm-full'),
  ('parity-member', 5, 'Checked in: Twice', 'check_in', 'm-twice');
insert into public.buzz_event_rsvp ("eventId", "userId", "createdAt") values
  ('r-has', 'parity-member', ${MS} - interval '3 hours'),
  ('r-room', 'parity-waiter', ${MS} - interval '3 hours'),
  ('r-full', 'parity-waiter', ${MS} - interval '3 hours'),
  ('r-full', 'parity-waiter-2', ${MS} - interval '2 hours'),
  ('r-line', 'parity-member', ${MS} - interval '4 hours'),
  ('r-free', 'parity-member', ${MS} - interval '4 hours'),
  ('r-begun', 'parity-member', ${MS} - interval '1 day'),
  ('r-hidden', 'parity-member', ${MS} - interval '1 day'),
  ('r-gap', 'parity-waiter', ${MS} - interval '3 hours'),
  ('r-self', 'parity-waiter', ${MS} - interval '3 hours'),
  ('r-stuck', 'parity-waiter', ${MS} - interval '3 hours'),
  ('r-head', 'parity-waiter', ${MS} - interval '3 hours'),
  ('r-stale', 'parity-member', ${MS} - interval '4 hours'),
  ('r-stale', 'parity-officer', ${MS} - interval '4 hours'),
  ('r-stale2', 'parity-waiter', ${MS} - interval '3 hours'),
  ('r-stale2', 'parity-nameless', ${MS} - interval '3 hours');
insert into public.buzz_event_waitlist ("eventId", "userId", "createdAt") values
  ('r-gap', 'parity-nameless', ${MS} - interval '2 hours'),
  ('r-gap', 'parity-waiter-2', ${MS} - interval '1 hour'),
  ('r-stuck', 'parity-nameless', ${MS} - interval '2 hours'),
  ('r-stuck', 'parity-waiter-2', ${MS} - interval '1 hour'),
  ('r-head', 'parity-nameless', ${MS} - interval '2 hours'),
  ('r-head', 'parity-waiter-2', ${MS} - interval '1 hour'),
  ('r-stale', 'parity-officer', ${MS} - interval '3 hours'),
  ('r-stale', 'parity-nameless', ${MS} - interval '1 hour'),
  ('r-stale2', 'parity-nameless', ${MS} - interval '2 hours'),
  ('r-self', 'parity-member', ${MS} - interval '1 hour'),
  ('r-full', 'parity-nameless', ${MS} - interval '90 minutes'),
  ('r-line', 'parity-nameless', ${MS} - interval '2 hours'),
  ('r-line', 'parity-waiter', ${MS} - interval '1 hour'),
  ('r-free', 'parity-nameless', ${MS} - interval '2 hours'),
  ('r-free', 'parity-waiter', ${MS} - interval '1 hour'),
  ('r-begun', 'parity-nameless', ${MS} - interval '1 day');
`;

const seed = async (sql: SQL) => {
  await sql.unsafe(SEED);
};

/** The code on the projector for an event right now. */
const shown = (id: string, checkInCode: string) => () =>
  checkInCodeFor({ id, checkInCode }, Date.now());

const OPEN = shown("m-open", "OPEN2345");

/** A code as a member types it: lower case, with spaces and dashes. */
const typed = () => {
  const code = OPEN();
  return `${code.slice(0, 4)}-${code.slice(4, 8)} ${code.slice(8, 12)}-${code.slice(12)}`.toLowerCase();
};

/** `event.checkIn` with the code `code()` returns, read when each side calls. */
const scan = (name: string, as: Who, code: () => string): Case => ({
  name: `event.checkIn: ${name}`,
  path: "event.checkIn",
  as,
  seed,
  get input() {
    return { code: code() };
  },
});

/** `event.rsvp` and `event.cancelRsvp` on an event of the seed. */
const seat = (
  proc: "rsvp" | "cancelRsvp",
  name: string,
  as: Who,
  eventId: string,
): Case => ({
  name: `event.${proc}: ${name}`,
  path: `event.${proc}`,
  as,
  input: { eventId },
  seed,
});

export const CASES: Case[] = [
  // checkIn
  scan("an event with no seats limit", "member", OPEN),
  scan(
    "an event with one seat free, which is counted",
    "member",
    shown("m-seats", "SEAT2345"),
  ),
  scan("an officer scans like a member", "officer", OPEN),
  scan("a member with no name", "nameless", OPEN),
  scan("typed in lower case with spaces and dashes", "nameless", typed),
  scan("a full event", "member", shown("m-full", "FULL2345")),
  scan("a member already inside", "member", shown("m-twice", "TWIC2345")),
  scan("a door switched off", "member", shown("m-off", "OFFF2345")),
  scan("an archived event", "member", shown("m-hidden", "HIDE2345")),
  scan("a talk of three days ago", "member", shown("m-past", "PAST2345")),
  scan(
    "an event that opens in three hours",
    "member",
    shown("m-early", "EARL2345"),
  ),
  scan("the stored key alone", "member", () => "OPEN2345"),
  scan("a guess at the MAC", "member", () => "OPEN234522222222"),
  scan("another event's MAC", "member", shown("m-seats", "OPEN2345")),
  scan("a key nobody holds", "member", () => "ZZZZ2345ZZZZ2345"),
  scan("three characters", "member", () => "abc"),
  scan("33 characters", "member", () => "a".repeat(33)),
  scan("anonymous", "anonymous", OPEN),
  scan("an expired session", "expired", OPEN),

  // rsvp
  seat("rsvp", "an event open to anyone", "member", "r-open"),
  seat("rsvp", "an officer RSVPs like a member", "officer", "r-open"),
  seat("rsvp", "a repeat changes nothing", "member", "r-has"),
  seat("rsvp", "the last seat but one", "member", "r-room"),
  seat("rsvp", "a full event: place two in line", "member", "r-full"),
  seat("rsvp", "a full event: place three in line", "officer", "r-line"),
  seat("rsvp", "asking again keeps the place in line", "nameless", "r-line"),
  seat(
    "rsvp",
    "two free seats while two members wait: the line is moved up, and the member waits behind it",
    "member",
    "r-gap",
  ),
  seat(
    "rsvp",
    "a seat left after the line has had its share: seated",
    "member",
    "r-stuck",
  ),
  seat(
    "rsvp",
    "the head of the line asks for a free seat: seated, and told once",
    "nameless",
    "r-head",
  ),
  seat(
    "rsvp",
    "a free seat while two members wait for it: the member waits behind the head",
    "member",
    "r-head",
  ),
  seat(
    "rsvp",
    "a place in line left by a member who holds a seat is not waiting: seated",
    "member",
    "r-stale2",
  ),
  seat(
    "rsvp",
    "no limit, a place in line left behind goes with the seat",
    "nameless",
    "r-free",
  ),
  seat(
    "rsvp",
    "a member who waits alone and a seat is free: seated, and their place in line goes",
    "member",
    "r-self",
  ),
  seat("rsvp", "an event that has started", "member", "r-begun"),
  seat("rsvp", "an archived event", "officer", "r-hidden"),
  seat("rsvp", "an event that does not exist", "member", "r-nope"),
  seat("rsvp", "no event", "member", ""),
  seat("rsvp", "no session", "anonymous", "r-open"),

  // cancelRsvp
  seat("cancelRsvp", "an event open to anyone", "member", "r-has"),
  seat(
    "cancelRsvp",
    "a seat, which moves the first in line up",
    "member",
    "r-line",
  ),
  seat(
    "cancelRsvp",
    "a place in line, which frees no seat",
    "nameless",
    "r-line",
  ),
  seat(
    "cancelRsvp",
    "a seat, which goes to the member waiting and not to a stale place in line ahead of them",
    "member",
    "r-stale",
  ),
  seat("cancelRsvp", "a seat where the limit was lifted", "member", "r-free"),
  seat(
    "cancelRsvp",
    "a seat at an event that has started",
    "member",
    "r-begun",
  ),
  seat("cancelRsvp", "a seat at an archived event", "member", "r-hidden"),
  seat("cancelRsvp", "an event the member is not in", "member", "r-open"),
  seat("cancelRsvp", "an event that does not exist", "member", "r-nope"),
  seat("cancelRsvp", "no event", "member", ""),
  seat("cancelRsvp", "no session", "anonymous", "r-has"),
];
