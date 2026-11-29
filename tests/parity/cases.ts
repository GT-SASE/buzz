import type { SQL } from "bun";

import { nextSemester, semester } from "../../packages/api/src/terms";

import type { Case, TsCall, Who } from "./harness";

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
  ...COMMITTEE,
];
