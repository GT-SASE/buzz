import type { SQL } from "bun";

import { previousSemester } from "../../packages/api/src/terms";
import type { Case, Who } from "./harness";
import {
  all,
  call,
  group,
  MEMBER,
  NAMELESS,
  OFFICER,
  OLD_TERM,
  query,
  seat,
  signup,
  TERM,
  YEAR,
  type Seed,
} from "./mentorship";

/**
 * The parity cases of the officer side of `mentorship`. `list` and `semesters`
 * are `readOnly` queries, as a shadowed one must be; the rest are mutations, so
 * the harness compares the rows each leaves in every table, the ledger, the
 * audit log and the limiter among them. Signups and groups are seeded for the
 * school year and the semester it is now (both sides run within seconds of each
 * other), as the member's cases are.
 *
 * `list` has no two signups changed at the same instant, because the order of a
 * tie is the plan's. Where a case seats two members of a group the two are not
 * both mentors, as in the member's cases.
 */

/** The other semester of the school year it is now. */
const OTHER_TERM = TERM.startsWith("fall")
  ? `spring-${YEAR.slice(5)}`
  : `fall-${YEAR.slice(0, 4)}`;

/** A group of a semester of this school year, whichever semester that is. */
const groupOf =
  (id: string, name: string, term: string, open = true): Seed =>
  async (sql: SQL) => {
    await sql`insert into public.buzz_kin_group (id, year, semester, name, "isOpen", "updatedAt")
      values (${id}, ${YEAR}, ${term}, ${name}, ${open}, now())`;
  };

/** Puts a signup's last change a number of hours back, so a list has an order. */
const changed =
  (user: string, hours: number): Seed =>
  async (sql: SQL) => {
    await sql`update public.buzz_mentorship_enrollment set "updatedAt" = now() - ${hours * 3600} * interval '1 second'
      where "userId" = ${user} and year = ${YEAR}`;
  };

/** Last semester's groups, from which a carry forward copies. */
const lastSemester = (): Seed => {
  const from = previousSemester(TERM);
  return async (sql: SQL) => {
    await sql`insert into public.buzz_kin_group (id, year, semester, name, description, capacity, "isOpen", "updatedAt") values
      ('parity-from-1', ${YEAR}, ${from}, 'Alpha', 'Meets Tuesdays', 8, false, now()),
      ('parity-from-2', ${YEAR}, ${from}, 'Beta', null, null, true, now())`;
  };
};

const hive = all(
  group("parity-g1", "Hive"),
  signup(MEMBER, "mentee", "enrolled", { points: 3 }),
  signup(OFFICER, "mentor", "enrolled", { points: 8 }),
  seat(MEMBER, "parity-g1", 3),
  seat(OFFICER, "parity-g1", 8),
);

const officerCall = (
  path: string,
  name: string,
  input: unknown,
  more: Partial<Case> = {},
): Case => call(path, "officer", name, { input, ...more });

const refused = (path: string, input: unknown): Case[] =>
  (["member", "anonymous"] as Who[]).map((who) =>
    call(
      path,
      who,
      `${who === "member" ? "a member" : "no session"} is refused`,
      {
        input,
        seed: hive,
      },
    ),
  );

export const CASES: Case[] = [
  query("mentorship.list", "officer", "no signups"),
  query(
    "mentorship.list",
    "officer",
    "the year's signups, newest change first",
    {
      seed: all(
        groupOf("parity-g1", "Hive", TERM),
        signup(MEMBER, "mentee", "enrolled", { points: 3, note: "CS" }),
        signup(OFFICER, "mentor", "enrolled", { points: 8 }),
        signup(NAMELESS, "mentee", "withdrawn"),
        seat(MEMBER, "parity-g1", 3),
        changed(MEMBER, 3),
        changed(OFFICER, 1),
        changed(NAMELESS, 2),
      ),
    },
  ),
  query("mentorship.list", "superAdmin", "a super admin reads the same", {
    seed: all(signup(MEMBER, "mentee"), changed(MEMBER, 1)),
  }),
  query(
    "mentorship.list",
    "officer",
    "an earlier semester's year, with its seats",
    {
      input: { semester: OLD_TERM },
      seed: all(
        group("parity-old", "Old hive", { term: OLD_TERM }),
        signup(MEMBER, "mentee", "enrolled", { year: "2019-2020", points: 40 }),
        signup(OFFICER, "mentor", "enrolled", { year: "2019-2020", points: 2 }),
        signup(NAMELESS, "mentee"),
        seat(MEMBER, "parity-old", 40, OLD_TERM),
        changed(NAMELESS, 1),
      ),
    },
  ),
  query("mentorship.list", "officer", "a semester that is not one", {
    input: { semester: "winter-2026" },
  }),
  query("mentorship.list", "member", "a member is refused", { seed: hive }),
  query("mentorship.list", "anonymous", "no session is refused"),

  query("mentorship.semesters", "officer", "this semester alone"),
  query(
    "mentorship.semesters",
    "officer",
    "every semester with a group or a signup",
    {
      seed: all(
        group("parity-g1", "Hive"),
        group("parity-old", "Old hive", { term: OLD_TERM }),
        signup(MEMBER, "mentee", "enrolled", { year: "2019-2020" }),
        signup(OFFICER, "mentor", "enrolled", { year: "2022-2023" }),
        signup(NAMELESS, "mentee"),
      ),
    },
  ),
  query("mentorship.semesters", "member", "a member is refused"),
  query("mentorship.semesters", "anonymous", "no session is refused"),

  officerCall(
    "mentorship.setStatus",
    "enrolls someone who signed up",
    { userId: MEMBER, status: "enrolled" },
    { seed: signup(MEMBER, "mentee", "interested", { points: 4 }) },
  ),
  officerCall(
    "mentorship.setStatus",
    "withdrawing takes this semester's seat, points kept",
    { userId: MEMBER, status: "withdrawn" },
    { seed: hive },
  ),
  officerCall(
    "mentorship.setStatus",
    "back to interested takes the seat",
    { userId: MEMBER, status: "interested" },
    { seed: hive },
  ),
  officerCall(
    "mentorship.setStatus",
    "enrolling leaves the seat",
    { userId: MEMBER, status: "enrolled" },
    { seed: hive },
  ),
  officerCall("mentorship.setStatus", "someone with no signup", {
    userId: MEMBER,
    status: "enrolled",
  }),
  officerCall(
    "mentorship.setStatus",
    "last year's signup does not count",
    { userId: MEMBER, status: "enrolled" },
    { seed: signup(MEMBER, "mentee", "interested", { year: "2019-2020" }) },
  ),
  officerCall("mentorship.setStatus", "no user id", {
    userId: "",
    status: "enrolled",
  }),
  ...refused("mentorship.setStatus", { userId: MEMBER, status: "withdrawn" }),

  officerCall(
    "mentorship.awardPoints",
    "adds to the signup and the seat, and writes the ledger and the audit log",
    { userId: MEMBER, points: 5 },
    { seed: hive },
  ),
  officerCall(
    "mentorship.awardPoints",
    "a member with no seat",
    { userId: MEMBER, points: 50 },
    { seed: signup(MEMBER, "mentee", "enrolled", { points: 12 }) },
  ),
  officerCall("mentorship.awardPoints", "someone with no signup", {
    userId: MEMBER,
    points: 5,
  }),
  officerCall(
    "mentorship.awardPoints",
    "last year's signup does not count",
    { userId: MEMBER, points: 5 },
    { seed: signup(MEMBER, "mentee", "enrolled", { year: "2019-2020" }) },
  ),
  officerCall("mentorship.awardPoints", "no points", {
    userId: MEMBER,
    points: 0,
  }),
  officerCall("mentorship.awardPoints", "more than 50", {
    userId: MEMBER,
    points: 51,
  }),
  officerCall("mentorship.awardPoints", "a negative number", {
    userId: MEMBER,
    points: -5,
  }),
  officerCall("mentorship.awardPoints", "no user id", {
    userId: "",
    points: 5,
  }),
  ...refused("mentorship.awardPoints", { userId: MEMBER, points: 5 }),

  officerCall("mentorship.createGroup", "makes a group of this semester", {
    name: "Honeycomb",
    description: "Fridays at 5",
    capacity: 4,
    isOpen: true,
  }),
  officerCall(
    "mentorship.createGroup",
    "trims, and stores a blank description as none",
    {
      name: "  Honeycomb \n",
      description: "   ",
      capacity: null,
      isOpen: false,
    },
  ),
  officerCall("mentorship.createGroup", "no description", {
    name: "Honeycomb",
    capacity: null,
    isOpen: true,
  }),
  officerCall(
    "mentorship.createGroup",
    "a name already here, in another letter case",
    { name: "HIVE", capacity: null, isOpen: true },
    { seed: group("parity-g1", "Hive") },
  ),
  officerCall(
    "mentorship.createGroup",
    "a name of another semester is free",
    { name: "Old hive", capacity: null, isOpen: true },
    { seed: group("parity-old", "Old hive", { term: OLD_TERM }) },
  ),
  officerCall("mentorship.createGroup", "a blank name", {
    name: "   ",
    capacity: null,
    isOpen: true,
  }),
  officerCall("mentorship.createGroup", "a name of 80 characters", {
    name: "x".repeat(80),
    capacity: 100,
    isOpen: true,
  }),
  officerCall("mentorship.createGroup", "a name of 81 characters", {
    name: "x".repeat(81),
    capacity: null,
    isOpen: true,
  }),
  officerCall("mentorship.createGroup", "a description of 601 characters", {
    name: "Honeycomb",
    description: "y".repeat(601),
    capacity: null,
    isOpen: true,
  }),
  // zod 4 counts a string's limits in code points: an emoji is 1, though
  // JavaScript's `.length` says 2.
  officerCall("mentorship.createGroup", "a name of 80 emoji", {
    name: "😀".repeat(80),
    capacity: null,
    isOpen: true,
  }),
  officerCall("mentorship.createGroup", "a name of 81 emoji", {
    name: "😀".repeat(81),
    capacity: null,
    isOpen: true,
  }),
  officerCall("mentorship.createGroup", "a description of 600 emoji", {
    name: "Honeycomb",
    description: `  ${"😀".repeat(600)} `,
    capacity: null,
    isOpen: true,
  }),
  officerCall("mentorship.createGroup", "a description of 601 emoji", {
    name: "Honeycomb",
    description: "😀".repeat(601),
    capacity: null,
    isOpen: true,
  }),
  officerCall("mentorship.createGroup", "no seats", {
    name: "Honeycomb",
    capacity: 0,
    isOpen: true,
  }),
  officerCall("mentorship.createGroup", "more than 100 seats", {
    name: "Honeycomb",
    capacity: 101,
    isOpen: true,
  }),
  ...refused("mentorship.createGroup", {
    name: "Honeycomb",
    capacity: null,
    isOpen: true,
  }),

  officerCall(
    "mentorship.carryForwardGroups",
    "copies last semester's groups",
    undefined,
    {
      seed: lastSemester(),
    },
  ),
  officerCall(
    "mentorship.carryForwardGroups",
    "a name already here is left alone, in any letter case",
    undefined,
    {
      seed: all(lastSemester(), group("parity-mine", "ALPHA", { capacity: 3 })),
    },
  ),
  officerCall(
    "mentorship.carryForwardGroups",
    "everything is already here",
    undefined,
    {
      seed: all(
        lastSemester(),
        group("parity-a", "alpha"),
        group("parity-b", "beta"),
      ),
    },
  ),
  officerCall("mentorship.carryForwardGroups", "nothing to copy", undefined),
  ...refused("mentorship.carryForwardGroups", undefined),

  officerCall(
    "mentorship.updateGroup",
    "changes a group",
    {
      id: "parity-g1",
      name: " Hive 2 ",
      description: "",
      capacity: 6,
      isOpen: false,
    },
    { seed: group("parity-g1", "Hive", { description: "old" }) },
  ),
  officerCall(
    "mentorship.updateGroup",
    "changes a group of an earlier semester",
    { id: "parity-old", name: "Old hive 2", capacity: null, isOpen: true },
    { seed: group("parity-old", "Old hive", { term: OLD_TERM }) },
  ),
  officerCall(
    "mentorship.updateGroup",
    "a rename onto another group's name",
    { id: "parity-g1", name: "COMB", capacity: null, isOpen: true },
    { seed: all(group("parity-g1", "Hive"), group("parity-g2", "Comb")) },
  ),
  officerCall(
    "mentorship.updateGroup",
    "a rename that changes only the letter case",
    { id: "parity-g1", name: "HIVE", capacity: null, isOpen: true },
    { seed: group("parity-g1", "Hive") },
  ),
  officerCall("mentorship.updateGroup", "a group that does not exist", {
    id: "nope",
    name: "Hive",
    capacity: null,
    isOpen: true,
  }),
  officerCall("mentorship.updateGroup", "a blank name", {
    id: "parity-g1",
    name: " ",
    capacity: null,
    isOpen: true,
  }),
  officerCall(
    "mentorship.updateGroup",
    "a name of 80 emoji",
    { id: "parity-g1", name: "😀".repeat(80), capacity: null, isOpen: true },
    { seed: group("parity-g1", "Hive") },
  ),
  officerCall(
    "mentorship.updateGroup",
    "a name of 81 emoji",
    { id: "parity-g1", name: "😀".repeat(81), capacity: null, isOpen: true },
    { seed: group("parity-g1", "Hive") },
  ),
  ...refused("mentorship.updateGroup", {
    id: "parity-g1",
    name: "Hive 2",
    capacity: null,
    isOpen: true,
  }),

  officerCall(
    "mentorship.deleteGroup",
    "sends its members back to signed up, points kept",
    { id: "parity-g1" },
    { seed: hive },
  ),
  officerCall(
    "mentorship.deleteGroup",
    "keeps enrollment for someone still seated in another semester of the year",
    { id: "parity-g1" },
    {
      seed: all(
        groupOf("parity-g1", "Hive", TERM),
        groupOf("parity-g2", "Comb", OTHER_TERM),
        signup(MEMBER, "mentee", "enrolled", { points: 3 }),
        signup(OFFICER, "mentee", "enrolled", { points: 8 }),
        seat(MEMBER, "parity-g1", 3, TERM),
        seat(MEMBER, "parity-g2", 1, OTHER_TERM),
        seat(OFFICER, "parity-g1", 8, TERM),
      ),
    },
  ),
  officerCall(
    "mentorship.deleteGroup",
    "a group nobody sits in",
    { id: "parity-g1" },
    {
      seed: all(
        group("parity-g1", "Hive"),
        signup(MEMBER, "mentee", "enrolled"),
      ),
    },
  ),
  officerCall("mentorship.deleteGroup", "a group that does not exist", {
    id: "nope",
  }),
  ...refused("mentorship.deleteGroup", { id: "parity-g1" }),

  officerCall(
    "mentorship.assignGroup",
    "places a member in an invite-only, full group",
    { userId: NAMELESS, groupId: "parity-g1" },
    {
      seed: all(
        group("parity-g1", "Hive", { capacity: 1, open: false }),
        signup(OFFICER, "mentor", "enrolled"),
        seat(OFFICER, "parity-g1"),
        signup(NAMELESS, "mentee", "interested", { points: 6 }),
      ),
    },
  ),
  officerCall(
    "mentorship.assignGroup",
    "moves a seat with its points",
    { userId: MEMBER, groupId: "parity-g2" },
    { seed: all(hive, group("parity-g2", "Comb")) },
  ),
  officerCall(
    "mentorship.assignGroup",
    "the group the member is already in",
    { userId: MEMBER, groupId: "parity-g1" },
    { seed: hive },
  ),
  officerCall(
    "mentorship.assignGroup",
    "no group takes the member out, back to signed up",
    { userId: MEMBER, groupId: null },
    { seed: hive },
  ),
  officerCall(
    "mentorship.assignGroup",
    "no group for a member with no seat",
    { userId: MEMBER, groupId: null },
    { seed: signup(MEMBER, "mentee", "enrolled") },
  ),
  officerCall(
    "mentorship.assignGroup",
    "someone with no signup",
    { userId: MEMBER, groupId: "parity-g1" },
    { seed: group("parity-g1", "Hive") },
  ),
  officerCall(
    "mentorship.assignGroup",
    "a group that does not exist",
    { userId: MEMBER, groupId: "nope" },
    { seed: signup(MEMBER, "mentee") },
  ),
  officerCall(
    "mentorship.assignGroup",
    "a group of another semester",
    { userId: MEMBER, groupId: "parity-old" },
    {
      seed: all(
        signup(MEMBER, "mentee"),
        group("parity-old", "Old hive", { term: OLD_TERM }),
      ),
    },
  ),
  officerCall("mentorship.assignGroup", "an empty group id", {
    userId: MEMBER,
    groupId: "",
  }),
  ...refused("mentorship.assignGroup", { userId: MEMBER, groupId: null }),

  officerCall(
    "mentorship.awardGroupPoints",
    "pays every member, with a ledger row each and one audit row",
    { groupId: "parity-g1", points: 3 },
    { seed: hive },
  ),
  officerCall(
    "mentorship.awardGroupPoints",
    "a seat with no signup is paid and has no ledger row",
    { groupId: "parity-g1", points: 3 },
    {
      seed: all(hive, signup(NAMELESS, "mentee"), seat(NAMELESS, "parity-g1")),
    },
  ),
  officerCall(
    "mentorship.awardGroupPoints",
    "a seat whose signup is not this year's",
    { groupId: "parity-g1", points: 3 },
    {
      seed: all(
        group("parity-g1", "Hive"),
        signup(MEMBER, "mentee", "enrolled", { year: "2019-2020" }),
        seat(MEMBER, "parity-g1"),
      ),
    },
  ),
  officerCall(
    "mentorship.awardGroupPoints",
    "another group is not paid",
    { groupId: "parity-g1", points: 3 },
    {
      seed: all(
        hive,
        group("parity-g2", "Comb"),
        signup(NAMELESS, "mentee", "enrolled", { points: 1 }),
        seat(NAMELESS, "parity-g2", 1),
      ),
    },
  ),
  officerCall(
    "mentorship.awardGroupPoints",
    "an earlier semester's group pays that year's signups",
    { groupId: "parity-old", points: 4 },
    {
      seed: all(
        group("parity-old", "Old hive", { term: OLD_TERM }),
        signup(MEMBER, "mentee", "enrolled", { year: "2019-2020", points: 40 }),
        signup(OFFICER, "mentor", "enrolled", { points: 2 }),
        seat(MEMBER, "parity-old", 40, OLD_TERM),
      ),
    },
  ),
  officerCall(
    "mentorship.awardGroupPoints",
    "an empty group",
    { groupId: "parity-g1", points: 3 },
    { seed: group("parity-g1", "Hive") },
  ),
  officerCall("mentorship.awardGroupPoints", "a group that does not exist", {
    groupId: "nope",
    points: 3,
  }),
  officerCall("mentorship.awardGroupPoints", "no points", {
    groupId: "parity-g1",
    points: 0,
  }),
  officerCall("mentorship.awardGroupPoints", "more than 50", {
    groupId: "parity-g1",
    points: 51,
  }),
  officerCall("mentorship.awardGroupPoints", "no group id", {
    groupId: "",
    points: 3,
  }),
  ...refused("mentorship.awardGroupPoints", {
    groupId: "parity-g1",
    points: 3,
  }),
];
