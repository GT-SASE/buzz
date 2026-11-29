import type { SQL } from "bun";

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

// P14. The members the member cases act on, and an afternoon of attendance.
const OFFICER = "parity-officer";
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
  call("member.exportRoster", "a member is refused", { input: {} }),
  call("member.revokeSessions", "drops every session of a member", {
    as: "officer",
    seed: withSessions,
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
];
