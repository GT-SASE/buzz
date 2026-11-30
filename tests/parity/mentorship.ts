import type { SQL } from "bun";

import { schoolYear, semester } from "../../packages/api/src/terms";
import type { Case, Who } from "./harness";

/**
 * The parity cases of the member side of `mentorship`. The queries are
 * `readOnly`, as a shadowed one must be. The harness compares answers (a
 * refused call by its code, and a validation error by the fields it names) and
 * the rows of every table, so each mutation also compares the signup, the seat
 * and the rate-limit row it leaves.
 *
 * Signups and groups are seeded for the school year and the semester it is
 * now; both sides run within seconds of each other. The fixed callers are the
 * users "parity-<who>" (see harness.ts): the member is "Parity Member", the
 * officer "Parity Officer" and the nameless one has no name. A group holds one
 * mentor at most, because the TypeScript lists a group's mentors in the
 * database's order and the Go query does too, which two plans may not share.
 *
 * Not covered: a role the contract does not name (`"admin"`). The facade
 * refuses it before Go is asked, as a plain BAD_REQUEST, where zod's error
 * carries the field.
 */

export const YEAR = schoolYear(new Date());
export const TERM = semester(new Date());
export const OLD_TERM = "fall-2019";

export const MEMBER = "parity-member";
export const OFFICER = "parity-officer";
export const NAMELESS = "parity-nameless";

export type Seed = (sql: SQL) => Promise<void>;
export const all =
  (...steps: Seed[]): Seed =>
  async (sql) => {
    for (const step of steps) await step(sql);
  };

export const signup =
  (
    user: string,
    role: "mentor" | "mentee",
    status: "interested" | "enrolled" | "withdrawn" = "interested",
    more: { note?: string; points?: number; year?: string } = {},
  ): Seed =>
  async (sql) => {
    const enrolledAt = status === "enrolled" ? new Date() : null;
    await sql`insert into public.buzz_mentorship_enrollment ("userId", year, role, status, note, points, "enrolledAt", "updatedAt")
      values (${user}, ${more.year ?? YEAR}, ${role}, ${status}, ${more.note ?? null}, ${more.points ?? 0}, ${enrolledAt}, now())`;
  };

export const group =
  (
    id: string,
    name: string,
    more: {
      capacity?: number;
      open?: boolean;
      description?: string;
      term?: string;
    } = {},
  ): Seed =>
  async (sql) => {
    const term = more.term ?? TERM;
    const year = term === TERM ? YEAR : "2019-2020";
    await sql`insert into public.buzz_kin_group (id, year, semester, name, description, capacity, "isOpen", "updatedAt")
      values (${id}, ${year}, ${term}, ${name}, ${more.description ?? null}, ${more.capacity ?? null}, ${more.open ?? true}, now())`;
  };

export const seat =
  (user: string, groupId: string, points = 0, term = TERM): Seed =>
  async (sql) => {
    await sql`insert into public.buzz_kin_membership ("userId", semester, "groupId", points)
      values (${user}, ${term}, ${groupId}, ${points})`;
  };

/** The member signed up and sitting in one group. */
const seated = all(
  signup(MEMBER, "mentee", "enrolled", { points: 3 }),
  group("parity-g1", "Hive"),
  seat(MEMBER, "parity-g1", 3),
);

/**
 * Two groups and three members: the officer mentors the first and has no name
 * shown in the second, where the nameless member mentors; the member is a
 * mentee in the first.
 */
const standings = all(
  group("parity-g1", "Hive", { capacity: 3, description: "Fridays at 5" }),
  group("parity-g2", "Apiary", { open: false }),
  signup(MEMBER, "mentee", "enrolled", { points: 3 }),
  signup(OFFICER, "mentor", "enrolled", { points: 8 }),
  signup(NAMELESS, "mentor", "enrolled", { points: 1 }),
  seat(MEMBER, "parity-g1", 3),
  seat(OFFICER, "parity-g1", 8),
  seat(NAMELESS, "parity-g2", 1),
);

export const call = (
  path: string,
  as: Who,
  name: string,
  more: Partial<Case> = {},
): Case => ({ name: `${path}: ${name}`, path, as, ...more });

export const query = (
  path: string,
  as: Who,
  name: string,
  more: Partial<Case> = {},
) => call(path, as, name, { readOnly: true, ...more });

const interest = (name: string, input: unknown, seed?: Seed) =>
  call("mentorship.expressInterest", "member", name, {
    input,
    ...(seed ? { seed } : {}),
  });

export const CASES: Case[] = [
  query("mentorship.mine", "member", "no signup yet"),
  query("mentorship.mine", "member", "a signup with a note and no group", {
    seed: signup(MEMBER, "mentor", "interested", { note: "CS, 3rd year" }),
  }),
  query("mentorship.mine", "member", "a signup with this semester's group", {
    seed: seated,
  }),
  query("mentorship.mine", "member", "last year's signup is not this year's", {
    seed: signup(MEMBER, "mentor", "enrolled", { year: "2019-2020" }),
  }),
  query("mentorship.mine", "member", "last semester's group does not carry", {
    seed: all(
      signup(MEMBER, "mentee"),
      group("parity-old", "Old hive", { term: OLD_TERM }),
      seat(MEMBER, "parity-old", 0, OLD_TERM),
    ),
  }),
  query("mentorship.mine", "anonymous", "no session is refused"),

  query("mentorship.groups", "member", "no groups"),
  query("mentorship.groups", "member", "groups by name with their standings", {
    seed: standings,
  }),
  query("mentorship.groups", "officer", "an officer reads the same list", {
    seed: standings,
  }),
  query("mentorship.groups", "member", "a seat with no signup is not counted", {
    seed: all(group("parity-g1", "Hive"), seat(OFFICER, "parity-g1", 9)),
  }),
  query("mentorship.groups", "member", "an earlier semester by name", {
    input: { semester: OLD_TERM },
    seed: all(
      group("parity-g1", "Hive"),
      group("parity-old", "Old hive", { term: OLD_TERM }),
      signup(OFFICER, "mentor", "enrolled", { year: "2019-2020", points: 2 }),
      seat(OFFICER, "parity-old", 2, OLD_TERM),
    ),
  }),
  query("mentorship.groups", "member", "a semester that is not one", {
    input: { semester: "winter-2026" },
  }),
  query("mentorship.groups", "anonymous", "no session is refused"),

  query("mentorship.myGroup", "member", "in no group", {
    seed: all(signup(MEMBER, "mentee"), group("parity-g1", "Hive")),
  }),
  query("mentorship.myGroup", "member", "a group with its roster", {
    seed: all(
      group("parity-g1", "Hive", { description: "Fridays at 5" }),
      signup(MEMBER, "mentee", "enrolled", { points: 3 }),
      signup(OFFICER, "mentor", "enrolled", { points: 8 }),
      signup(NAMELESS, "mentee", "enrolled"),
      seat(MEMBER, "parity-g1", 3),
      seat(OFFICER, "parity-g1", 8),
      seat(NAMELESS, "parity-g1"),
    ),
  }),
  query("mentorship.myGroup", "member", "another group is not shown", {
    seed: all(standings, group("parity-g3", "Comb")),
  }),
  query("mentorship.myGroup", "member", "a seat with no signup is not listed", {
    seed: all(
      group("parity-g1", "Hive"),
      signup(MEMBER, "mentee", "enrolled"),
      seat(MEMBER, "parity-g1"),
      seat(OFFICER, "parity-g1"),
    ),
  }),
  query("mentorship.myGroup", "anonymous", "no session is refused"),

  interest("a first signup", { role: "mentee", note: "CS, first year" }),
  interest("a signup with no note", { role: "mentor" }),
  interest("a note is trimmed", { role: "mentee", note: "  hello \n" }),
  interest("a blank note is stored as empty", { role: "mentee", note: "   " }),
  interest(
    "changes the role and note of a signup",
    { role: "mentor", note: "switching" },
    signup(MEMBER, "mentee", "interested", { note: "first note" }),
  ),
  interest(
    "an enrolled member stays enrolled",
    { role: "mentor" },
    signup(MEMBER, "mentee", "enrolled", { points: 4 }),
  ),
  interest(
    "a withdrawn signup comes back as interested",
    { role: "mentee" },
    signup(MEMBER, "mentee", "withdrawn", { points: 2 }),
  ),
  interest("a member in a group cannot change", { role: "mentor" }, seated),
  interest("a note of 400 characters", {
    role: "mentee",
    note: ` ${"x".repeat(400)} `,
  }),
  interest("a note over the limit", { role: "mentee", note: "x".repeat(401) }),
  // zod 4 counts a string's limits in code points: an emoji is 1, though
  // JavaScript's `.length` says 2.
  interest("a note of 400 emoji, which is 800 UTF-16 units", {
    role: "mentee",
    note: `  ${"😀".repeat(400)} `,
  }),
  interest("a note of 401 emoji is over the limit", {
    role: "mentee",
    note: "😀".repeat(401),
  }),
  call("mentorship.expressInterest", "anonymous", "no session is refused", {
    input: { role: "mentee" },
  }),

  call("mentorship.withdraw", "member", "withdraws an enrolled signup", {
    seed: signup(MEMBER, "mentee", "enrolled", { points: 5 }),
  }),
  call("mentorship.withdraw", "member", "someone with no signup"),
  call("mentorship.withdraw", "member", "last year's signup does not count", {
    seed: signup(MEMBER, "mentee", "enrolled", { year: "2019-2020" }),
  }),
  call("mentorship.withdraw", "member", "a member in a group cannot", {
    seed: seated,
  }),
  call("mentorship.withdraw", "anonymous", "no session is refused"),

  call("mentorship.joinGroup", "member", "joins an open group", {
    input: { groupId: "parity-g1" },
    seed: all(
      signup(MEMBER, "mentee", "interested", { points: 5 }),
      group("parity-g1", "Hive", { capacity: 2 }),
    ),
  }),
  call("mentorship.joinGroup", "member", "someone who has not signed up", {
    input: { groupId: "parity-g1" },
    seed: group("parity-g1", "Hive"),
  }),
  call("mentorship.joinGroup", "member", "a withdrawn signup", {
    input: { groupId: "parity-g1" },
    seed: all(
      signup(MEMBER, "mentee", "withdrawn"),
      group("parity-g1", "Hive"),
    ),
  }),
  call("mentorship.joinGroup", "member", "a group that does not exist", {
    input: { groupId: "nope" },
    seed: signup(MEMBER, "mentee"),
  }),
  call("mentorship.joinGroup", "member", "a group of another semester", {
    input: { groupId: "parity-old" },
    seed: all(
      signup(MEMBER, "mentee"),
      group("parity-old", "Old hive", { term: OLD_TERM }),
    ),
  }),
  call("mentorship.joinGroup", "member", "an invite-only group", {
    input: { groupId: "parity-g1" },
    seed: all(
      signup(MEMBER, "mentee"),
      group("parity-g1", "Hive", { open: false }),
    ),
  }),
  call("mentorship.joinGroup", "member", "a full group", {
    input: { groupId: "parity-g1" },
    seed: all(
      signup(MEMBER, "mentee"),
      signup(OFFICER, "mentor", "enrolled"),
      group("parity-g1", "Hive", { capacity: 1 }),
      seat(OFFICER, "parity-g1"),
    ),
  }),
  call("mentorship.joinGroup", "member", "a member who already has a seat", {
    input: { groupId: "parity-g2" },
    seed: all(seated, group("parity-g2", "Comb")),
  }),
  call("mentorship.joinGroup", "member", "no group id", {
    input: { groupId: "" },
  }),
  call("mentorship.joinGroup", "anonymous", "no session is refused", {
    input: { groupId: "parity-g1" },
  }),

  call("mentorship.leaveGroup", "member", "leaves, the points stay", {
    seed: seated,
  }),
  call("mentorship.leaveGroup", "member", "a member in no group", {
    seed: signup(MEMBER, "mentee"),
  }),
  call("mentorship.leaveGroup", "anonymous", "no session is refused"),
];
