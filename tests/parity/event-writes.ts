import type { SQL } from "bun";

import type { Case, TsCall, Who } from "./harness";

/**
 * The parity cases of the officer's `event` writes. Every one writes (an event, an
 * audit row, a ledger row, a rate-limit token), so none is `readOnly` and none can
 * be in `SHADOW`: the harness compares the rows each side leaves, the audit log
 * and the points ledger among them, as well as what each answered.
 *
 * Two things differ by design, and the cases account for them. TypeScript answers a
 * write with the whole row of the event, stored check-in key included, which Go
 * never sends (no response message has a field for it), so `withoutKey` drops it
 * from TypeScript's answer. And each side draws its own key for a new or revoked
 * event, so `drawn` has the harness compare the column by its shape. The code
 * `presentCode` answers is made from the key and the clock, so only its refusals
 * are cases here: the code itself is pinned by the vectors of
 * tests/api/check-in-code-vectors.test.ts and internal/checkincode, and checked
 * through Go's handler in internal/rpc/event.
 *
 * No event that a case moves or cancels has an RSVP who would be emailed, as TS
 * and Go have no mail account here; the one that does counts them as not sent on
 * both sides, which is the answer compared.
 */

const MS = "date_trunc('milliseconds', now())";
const DAY = 86_400_000;
const HOUR = 3_600_000;
const soon = (days: number) => new Date(Date.now() + days * DAY);
const PARTY = "\u{1F389}";

/**
 * Events and who is at them. `w-open` started an hour ago with its door on,
 * `w-off` has its door switched off, `w-past` was three days ago, `w-hidden` is
 * archived, `w-seats` has one seat (taken by the member, who is checked in, with a
 * waiter in line), `w-soon` and `w-later` are a weekly series with two RSVPs and
 * a waitlist, and `w-far` is in ten days with an RSVP. `w-back` and `w-back2` are
 * cancelled with a seat free and a waiter in line (the member goes to the second),
 * `w-late` has started with a seat free, `w-line` has no limit and a place in line
 * left from before it was lifted, and `w-recap` has no limit and three going.
 */
const SEED = `
insert into public.buzz_user (id, name, email, role) values
  ('parity-waiter', 'Parity Waiter', 'waiter@parity.test', 'MEMBER'),
  ('parity-waiter-2', 'Parity Waiter 2', 'waiter2@parity.test', 'MEMBER');
insert into public.buzz_event (id, title, description, location, "startsAt", "pointsValue", "checkInCode", "checkInEnabled", "maxCheckIns", "currentCheckIns", "archivedAt", "createdById") values
  ('w-open', 'Open GBM', null, null, ${MS} - interval '1 hour', 12, 'OPEN2345', true, null, 0, null, 'parity-officer'),
  ('w-off', 'Closed door', null, 'Klaus 1456', ${MS} - interval '90 minutes', 5, 'OFFF2345', false, null, 0, null, 'parity-officer'),
  ('w-past', 'Past talk', 'A talk', 'CULC', ${MS} - interval '3 days', 10, 'PAST2345', true, null, 0, null, 'parity-officer'),
  ('w-hidden', 'Archived', null, null, ${MS} + interval '2 days', 10, 'HIDE2345', true, null, 0, ${MS}, 'parity-officer'),
  ('w-seats', 'One seat', null, null, ${MS} + interval '1 day', 8, 'SEAT2345', true, 1, 1, null, 'parity-officer'),
  ('w-soon', 'Dinner', 'Dinner', 'Tech Green', ${MS} + interval '2 days', 10, 'SOON2345', true, 2, 0, null, 'parity-officer'),
  ('w-later', 'Dinner', 'Dinner', 'Tech Green', ${MS} + interval '9 days', 10, 'LATE2345', true, 2, 0, null, 'parity-officer'),
  ('w-far', 'Far off', null, null, ${MS} + interval '10 days', 10, 'FARR2345', true, null, 0, null, 'parity-officer'),
  ('w-back', 'Cancelled, seat free', null, null, ${MS} + interval '2 days', 10, 'BACK2345', true, 1, 0, ${MS} - interval '1 hour', 'parity-officer'),
  ('w-late', 'Started, seat free', null, null, ${MS} - interval '1 hour', 10, 'STRT2345', true, 2, 0, null, 'parity-officer'),
  ('w-back2', 'Cancelled, a member going', null, null, ${MS} + interval '2 days', 10, 'WBAK2345', true, 2, 0, ${MS} - interval '1 hour', 'parity-officer'),
  ('w-line', 'No limit, a place in line', null, null, ${MS} + interval '3 days', 10, 'WGNE2345', true, null, 0, null, 'parity-officer'),
  ('w-recap', 'No limit, three going', null, null, ${MS} + interval '3 days', 10, 'WRCP2345', true, null, 0, null, 'parity-officer');
insert into public.buzz_event_series_member ("eventId", "seriesId", cadence, "position") values
  ('w-soon', 'parity-series', 'weekly', 0),
  ('w-later', 'parity-series', 'weekly', 1);
insert into public.buzz_event_check_in ("eventId", "userId", method, "pointsEarned", "checkedInAt") values
  ('w-open', 'parity-member', 'code', 12, ${MS} - interval '30 minutes'),
  ('w-past', 'parity-nameless', 'manual', 5, ${MS} - interval '69 hours'),
  ('w-seats', 'parity-member', 'code', 8, ${MS} - interval '10 minutes');
insert into public.buzz_points_ledger ("userId", delta, reason, source, "eventId") values
  ('parity-member', 12, 'Open GBM', 'check_in', 'w-open'),
  ('parity-nameless', 5, 'Past talk', 'manual_check_in', 'w-past'),
  ('parity-member', 8, 'One seat', 'check_in', 'w-seats');
insert into public.buzz_event_rsvp ("eventId", "userId", "createdAt") values
  ('w-seats', 'parity-member', ${MS} - interval '3 hours'),
  ('w-soon', 'parity-member', ${MS} - interval '3 hours'),
  ('w-soon', 'parity-officer', ${MS} - interval '2 hours'),
  ('w-later', 'parity-member', ${MS} - interval '1 hour'),
  ('w-far', 'parity-member', ${MS} - interval '1 hour'),
  ('w-late', 'parity-member', ${MS} - interval '1 day'),
  ('w-back2', 'parity-member', ${MS} - interval '1 day'),
  ('w-line', 'parity-member', ${MS} - interval '1 day'),
  ('w-recap', 'parity-member', ${MS} - interval '1 day'),
  ('w-recap', 'parity-officer', ${MS} - interval '1 day'),
  ('w-recap', 'parity-nameless', ${MS} - interval '1 day');
insert into public.buzz_event_waitlist ("eventId", "userId", "createdAt") values
  ('w-back2', 'parity-waiter', ${MS} - interval '1 hour'),
  ('w-line', 'parity-nameless', ${MS} - interval '1 hour'),
  ('w-seats', 'parity-waiter', ${MS} - interval '2 hours'),
  ('w-seats', 'parity-waiter-2', ${MS} - interval '1 hour'),
  ('w-soon', 'parity-nameless', ${MS} - interval '90 minutes'),
  ('w-back', 'parity-waiter', ${MS} - interval '1 hour'),
  ('w-late', 'parity-waiter-2', ${MS} - interval '1 day');
`;

const seed = async (sql: SQL) => {
  await sql.unsafe(SEED);
};

type Procedures = Record<string, (input: unknown) => Promise<unknown>>;

/** What TypeScript answers, but for the stored key Go never sends. */
const withoutKey =
  (proc: string) =>
  async ({ caller, input }: TsCall) => {
    const row = (await (caller.event as unknown as Procedures)[proc]!(
      input,
    )) as Record<string, unknown>;
    delete row.checkInCode;
    return row;
  };

/** The shape of a key each side draws for itself. */
const DRAWN = { "buzz_event.checkInCode": /^[2-9A-HJKM-NP-TV-Z]{8}$/ };

/** A write on the seeded events. */
const write = (
  proc: string,
  name: string,
  as: Who,
  input: unknown,
  extra: Partial<Case> = {},
): Case => ({
  name: `event.${proc}: ${name}`,
  path: `event.${proc}`,
  as,
  input,
  seed,
  ...extra,
});

/** A write that answers a row of the event: the key is not compared. */
const row = (proc: string, name: string, as: Who, input: unknown): Case =>
  write(proc, name, as, input, { ts: withoutKey(proc), drawn: DRAWN });

const form = {
  title: "  Spring Gala ",
  description: "  Food and music ",
  location: "Tech Green",
  startsAt: soon(3),
  pointsValue: 15,
  maxCheckIns: 80,
};

/** The update that keeps an event as it is, but for what a case changes. */
const edit = (id: string, title: string, startsAt: Date) => ({
  id,
  title,
  startsAt,
  pointsValue: 10,
});

export const CASES: Case[] = [
  // create
  row("create", "a one-off, trimmed", "officer", form),
  row("create", "a super admin", "superAdmin", {
    title: "x",
    startsAt: soon(1),
    pointsValue: 0,
  }),
  row("create", "a weekly series of four", "officer", {
    ...form,
    repeat: { cadence: "weekly", count: 4 },
  }),
  row("create", "every two weeks until a date", "officer", {
    ...form,
    maxCheckIns: undefined,
    repeat: { cadence: "biweekly", until: soon(40) },
  }),
  row("create", "a series that fills all 26 places", "officer", {
    ...form,
    repeat: { cadence: "weekly", count: 26 },
  }),
  row("create", "text that trims to nothing", "officer", {
    title: "x",
    description: "   ",
    location: "   ",
    startsAt: soon(2),
    pointsValue: 1,
  }),
  row("create", "refuses a blank title", "officer", { ...form, title: " \t " }),
  row("create", "refuses a title of 201 characters", "officer", {
    ...form,
    title: "a".repeat(201),
  }),
  // zod 4 counts code points, so an emoji is one where `.length` says two.
  row(
    "create",
    "a title, a text and a place of emoji at the limit",
    "officer",
    {
      ...form,
      title: PARTY.repeat(200),
      description: PARTY.repeat(1000),
      location: PARTY.repeat(200),
    },
  ),
  row("create", "refuses a title of 201 emoji", "officer", {
    ...form,
    title: PARTY.repeat(201),
  }),
  row("create", "refuses a text of 1001 emoji", "officer", {
    ...form,
    description: PARTY.repeat(1001),
  }),
  row("update", "a title of 200 emoji", "officer", {
    ...edit("w-far", PARTY.repeat(200), soon(10)),
    location: PARTY.repeat(200),
  }),
  row("create", "refuses points over 100", "officer", {
    ...form,
    pointsValue: 101,
  }),
  row("create", "refuses no seats at all", "officer", {
    ...form,
    maxCheckIns: 0,
  }),
  row("create", "refuses a start over two years away", "officer", {
    ...form,
    startsAt: soon(800),
  }),
  row("create", "refuses both a count and an end date", "officer", {
    ...form,
    repeat: { cadence: "weekly", count: 3, until: soon(30) },
  }),
  row("create", "refuses neither a count nor an end date", "officer", {
    ...form,
    repeat: { cadence: "weekly" },
  }),
  row("create", "refuses 27 repeats", "officer", {
    ...form,
    repeat: { cadence: "weekly", count: 27 },
  }),
  row("create", "refuses an end date that leaves one event", "officer", {
    ...form,
    repeat: { cadence: "weekly", until: soon(4) },
  }),
  row("create", "a member is refused", "member", form),
  row("create", "no session is refused", "anonymous", form),

  // update
  row(
    "update",
    "the whole form, clearing what is left out",
    "officer",
    edit("w-open", "Renamed", new Date(Date.now() - HOUR)),
  ),
  row("update", "a new time and place, with RSVPs to tell", "officer", {
    ...edit("w-far", "Far off", soon(11)),
    location: "Klaus 1116",
  }),
  row("update", "a capacity on an event that had none", "officer", {
    ...edit("w-far", "Far off", soon(10)),
    maxCheckIns: 40,
  }),
  row("update", "more seats, which moves the waitlist up", "officer", {
    ...edit("w-seats", "One seat", soon(1)),
    maxCheckIns: 2,
  }),
  row("update", "the limit lifted, which moves everyone up", "officer", {
    ...edit("w-seats", "One seat", soon(1)),
  }),
  row("update", "one occurrence of a series", "officer", {
    ...edit("w-later", "Dinner, late", soon(9)),
    scope: "one",
  }),
  row("update", "this and the later ones of a series", "officer", {
    ...edit("w-soon", "Dinner, renamed", soon(2)),
    description: "Dinner",
    location: "Tech Green",
    pointsValue: 25,
    maxCheckIns: 2,
    scope: "future",
  }),
  row("update", "a series moved a day later", "officer", {
    ...edit("w-soon", "Dinner", new Date(Date.now() + 3 * DAY)),
    description: "Dinner",
    location: "Tech Green",
    maxCheckIns: 2,
    scope: "future",
  }),
  row("update", "the whole series on an event in none", "officer", {
    ...edit("w-far", "Far off, whole", soon(10)),
    scope: "future",
  }),
  row(
    "update",
    "an event that had started, moved to a later time, gives its free seat to the first in line",
    "officer",
    { ...edit("w-late", "Started, seat free", soon(2)), maxCheckIns: 2 },
  ),
  row(
    "update",
    "a rename of an event with no limit gives a place in line left behind a seat",
    "officer",
    edit("w-line", "No limit, renamed", soon(3)),
  ),
  row(
    "update",
    "a limit below the number going moves nobody up and evicts nobody",
    "officer",
    { ...edit("w-recap", "No limit, three going", soon(3)), maxCheckIns: 1 },
  ),
  row("update", "an event that does not exist", "officer", {
    ...edit("w-nope", "x", soon(1)),
  }),
  row("update", "refuses a blank title", "officer", {
    ...edit("w-far", " ", soon(10)),
  }),
  row("update", "refuses no id", "officer", { ...edit("", "x", soon(1)) }),
  row("update", "a member is refused", "member", {
    ...edit("w-far", "x", soon(10)),
  }),
  row("update", "no session is refused", "anonymous", {
    ...edit("w-far", "x", soon(10)),
  }),

  // setCheckInEnabled
  write("setCheckInEnabled", "closes an open door", "officer", {
    id: "w-open",
    enabled: false,
  }),
  write("setCheckInEnabled", "opens a closed door", "officer", {
    id: "w-off",
    enabled: true,
  }),
  write("setCheckInEnabled", "refuses to open an event that ended", "officer", {
    id: "w-past",
    enabled: true,
  }),
  write("setCheckInEnabled", "closes the door of a past event", "officer", {
    id: "w-past",
    enabled: false,
  }),
  write("setCheckInEnabled", "an event that does not exist", "officer", {
    id: "w-nope",
    enabled: true,
  }),
  write("setCheckInEnabled", "a member is refused", "member", {
    id: "w-open",
    enabled: false,
  }),
  write("setCheckInEnabled", "no session is refused", "anonymous", {
    id: "w-open",
    enabled: false,
  }),

  // setArchived
  write("setArchived", "cancels an event with RSVPs to tell", "officer", {
    id: "w-far",
    archived: true,
  }),
  write("setArchived", "restores one", "officer", {
    id: "w-hidden",
    archived: false,
  }),
  write(
    "setArchived",
    "restores an event whose seat was freed while it was cancelled, which gives it to the first in line",
    "officer",
    { id: "w-back", archived: false },
  ),
  write(
    "setArchived",
    "restores an event with a member going and a free seat, which moves up the one in line and tells them once",
    "officer",
    { id: "w-back2", archived: false },
  ),
  write("setArchived", "archives what is already archived", "officer", {
    id: "w-hidden",
    archived: true,
  }),
  write("setArchived", "cancels a past event, which tells nobody", "officer", {
    id: "w-past",
    archived: true,
  }),
  write("setArchived", "one occurrence of a series", "officer", {
    id: "w-soon",
    archived: true,
    scope: "one",
  }),
  write("setArchived", "this and the later ones of a series", "officer", {
    id: "w-soon",
    archived: true,
    scope: "future",
  }),
  write("setArchived", "an event that does not exist", "officer", {
    id: "w-nope",
    archived: true,
  }),
  write("setArchived", "a member is refused", "member", {
    id: "w-far",
    archived: true,
  }),
  write("setArchived", "no session is refused", "anonymous", {
    id: "w-far",
    archived: true,
  }),

  // regenerateCode
  write(
    "regenerateCode",
    "revokes the codes of an event",
    "officer",
    {
      id: "w-open",
    },
    { drawn: DRAWN },
  ),
  write(
    "regenerateCode",
    "an event that does not exist",
    "officer",
    {
      id: "w-nope",
    },
    { drawn: DRAWN },
  ),
  write("regenerateCode", "a member is refused", "member", { id: "w-open" }),
  write("regenerateCode", "no session is refused", "anonymous", {
    id: "w-open",
  }),

  // presentCode: the code itself depends on the clock, so only its refusals
  write("presentCode", "an event that does not exist", "officer", {
    id: "w-nope",
  }),
  write("presentCode", "no id", "officer", { id: "" }),
  write("presentCode", "a member is refused", "member", { id: "w-open" }),
  write("presentCode", "no session is refused", "anonymous", { id: "w-open" }),

  // manualCheckIn
  write("manualCheckIn", "checks in a member", "officer", {
    eventId: "w-open",
    email: "waiter@parity.test",
  }),
  write("manualCheckIn", "a member whose email is in capitals", "officer", {
    eventId: "w-open",
    email: "WAITER@Parity.Test",
  }),
  write("manualCheckIn", "a member with no name", "superAdmin", {
    eventId: "w-open",
    email: "nameless@parity.test",
  }),
  write("manualCheckIn", "an event with seats, past them", "officer", {
    eventId: "w-seats",
    email: "waiter@parity.test",
  }),
  write("manualCheckIn", "a member already checked in", "officer", {
    eventId: "w-open",
    email: "member@parity.test",
  }),
  write("manualCheckIn", "an archived event", "officer", {
    eventId: "w-hidden",
    email: "waiter@parity.test",
  }),
  write("manualCheckIn", "an event that does not exist", "officer", {
    eventId: "w-nope",
    email: "waiter@parity.test",
  }),
  write("manualCheckIn", "an email nobody has signed in with", "officer", {
    eventId: "w-open",
    email: "nobody@parity.test",
  }),
  write("manualCheckIn", "the officer's own email", "officer", {
    eventId: "w-open",
    email: "officer@parity.test",
  }),
  write("manualCheckIn", "refuses an address that is not one", "officer", {
    eventId: "w-open",
    email: "not an email",
  }),
  write("manualCheckIn", "refuses no event", "officer", {
    eventId: "",
    email: "waiter@parity.test",
  }),
  write("manualCheckIn", "a member is refused", "member", {
    eventId: "w-open",
    email: "waiter@parity.test",
  }),
  write("manualCheckIn", "no session is refused", "anonymous", {
    eventId: "w-open",
    email: "waiter@parity.test",
  }),

  // removeCheckIn
  write(
    "removeCheckIn",
    "undoes a check-in on an event with seats",
    "officer",
    {
      eventId: "w-seats",
      userId: "parity-member",
    },
  ),
  write("removeCheckIn", "undoes a manual check-in", "officer", {
    eventId: "w-past",
    userId: "parity-nameless",
  }),
  write(
    "removeCheckIn",
    "undoes a check-in on an event without seats",
    "officer",
    {
      eventId: "w-open",
      userId: "parity-member",
    },
  ),
  write("removeCheckIn", "removes what is not there", "officer", {
    eventId: "w-open",
    userId: "parity-waiter",
  }),
  write("removeCheckIn", "an event that does not exist", "officer", {
    eventId: "w-nope",
    userId: "parity-member",
  }),
  write("removeCheckIn", "refuses no member", "officer", {
    eventId: "w-open",
    userId: "",
  }),
  write("removeCheckIn", "a member is refused", "member", {
    eventId: "w-open",
    userId: "parity-member",
  }),
  write("removeCheckIn", "no session is refused", "anonymous", {
    eventId: "w-open",
    userId: "parity-member",
  }),
];
