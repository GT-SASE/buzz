import {
  ID,
  MEMBER,
  NAMELESS,
  OFFICER,
  PRESIDENT,
  TREASURER,
  all,
  approved,
  call,
  cast,
  checkIns,
  election,
  empty,
  minutesAgo,
  nominating,
  published,
  votingWithBallots,
  type Position,
  type Seed,
} from "./election";
import type { Case } from "./harness";

/**
 * The parity cases of the officer side of `election`, on the seeds of the member
 * side. `years` is the one query that is `readOnly` and in `SHADOW`: `list` runs
 * the lazy phase flips and `exportTally` writes an audit row and a rate-limit
 * token, so both are in `NEVER_SHADOW`. Every other case is a mutation, so it
 * compares the rows it leaves: the election, its positions and candidates, the
 * voter list, and the audit row.
 *
 * A case that tells members (see ANNOUNCED) compares the counts of the notice. The
 * parity server has no mail account, as the TypeScript side has none here, so
 * every send counts as failed on both sides.
 */

const days = (n: number) => new Date(Date.now() + n * 86_400_000);

const asOfficer = (
  path: string,
  name: string,
  input?: unknown,
  seed?: Seed,
  more: Partial<Case> = {},
): Case =>
  call(path, "officer", name, {
    ...(input === undefined ? {} : { input }),
    ...(seed ? { seed } : {}),
    ...more,
  });

/** A member and a signed-out caller are both refused, before anything is read. */
const refused = (
  path: string,
  input?: unknown,
  more: Partial<Case> = {},
): Case[] =>
  (["member", "anonymous"] as const).map((who) =>
    call(
      path,
      who,
      who === "member" ? "a member is refused" : "no session cookie is refused",
      { ...(input === undefined ? {} : { input }), ...more },
    ),
  );

const positionsOf = (n: number): Position[] =>
  Array.from({ length: n }, (_, i) => ({
    id: `parity-pos-${i + 1}`,
    title: `Position ${i + 1}`,
  }));

const titles = (n: number) => positionsOf(n).map((p) => p.title);

/** Two approved candidates for the president, so a tally has rows to order. */
const tallied: Position[] = [
  {
    id: PRESIDENT,
    title: "President",
    candidates: [
      ["parity-c-officer", OFFICER, "approved"],
      ["parity-c-member", MEMBER, "approved"],
    ],
  },
  {
    id: TREASURER,
    title: "Treasurer",
    candidates: [["parity-c-nameless", NAMELESS, "approved"]],
  },
];

/** Three ballots for the president and one for the treasurer. */
const ballots = all(
  cast(ID, PRESIDENT, OFFICER, "parity-c-officer"),
  cast(ID, PRESIDENT, MEMBER, "parity-c-officer"),
  cast(ID, PRESIDENT, NAMELESS, "parity-c-member"),
  cast(ID, TREASURER, OFFICER, "parity-c-nameless"),
);

const withBallots = (phase: string) =>
  all(
    election(ID, {
      phase,
      roll: [MEMBER, OFFICER, NAMELESS],
      positions: tallied,
    }),
    ballots,
  );

/** Voting is open with a list of nobody, so the flips that follow tell nobody. */
const votingEmpty = election(ID, {
  phase: "voting",
  roll: [],
  positions: approved,
});
const closedEmpty = election(ID, {
  phase: "closed",
  roll: [],
  positions: approved,
});
const publishedEmpty = election(ID, {
  phase: "published",
  roll: [],
  positions: approved,
});

const other = (id: string, year: string, createdAt?: string) =>
  election(id, {
    year,
    ...(createdAt ? { createdAt } : {}),
    positions: [{ id: `${id}-pos`, title: "Chair" }],
  });

const YEARS: Case[] = [
  asOfficer(
    "election.years",
    "this school year when there is no election",
    undefined,
    undefined,
    {
      readOnly: true,
    },
  ),
  asOfficer(
    "election.years",
    "every school year with an election, and this one, newest first",
    undefined,
    all(
      other("parity-el-a", "2019-2020"),
      other("parity-el-b", "2025-2026"),
      other("parity-el-c", "2019-2020"),
    ),
    { readOnly: true },
  ),
  asOfficer(
    "election.years",
    "this school year is listed once",
    undefined,
    empty,
    { readOnly: true },
  ),
  ...refused("election.years", undefined, { readOnly: true }),
];

const LIST: Case[] = [
  asOfficer("election.list", "no elections this school year"),
  asOfficer(
    "election.list",
    "an election taking nominations, with every candidate in any status",
    undefined,
    nominating,
  ),
  asOfficer(
    "election.list",
    "voting: turnout shows, counts do not, and the frozen list is counted",
    undefined,
    votingWithBallots,
  ),
  asOfficer(
    "election.list",
    "closed: counts show",
    undefined,
    withBallots("closed"),
  ),
  asOfficer("election.list", "published: counts show", undefined, published),
  asOfficer(
    "election.list",
    "another school year's elections",
    { year: "2019-2020" },
    all(other("parity-el-a", "2019-2020"), other("parity-el-b", "2025-2026")),
  ),
  asOfficer(
    "election.list",
    "this school year leaves the others out",
    undefined,
    all(other("parity-el-a", "2019-2020"), empty),
  ),
  asOfficer("election.list", "a null input is this school year", null, empty),
  asOfficer("election.list", "a year that is not a school year is refused", {
    year: "2019",
  }),
  asOfficer(
    "election.list",
    "two elections, newest first",
    undefined,
    all(
      election(ID, { createdAt: "2026-09-01T00:00:00Z" }),
      election("parity-el-2", {
        createdAt: "2026-10-01T00:00:00Z",
        positions: [{ id: "parity-pos-9", title: "Chair" }],
      }),
    ),
  ),
  asOfficer(
    "election.list",
    "a due election opens on the request",
    undefined,
    all(
      checkIns(MEMBER, 1),
      election(ID, { opensAt: minutesAgo(1), positions: approved }),
    ),
  ),
  asOfficer(
    "election.list",
    "a due election with nobody approved is stuck, and says why",
    undefined,
    election(ID, { opensAt: minutesAgo(1) }),
  ),
  asOfficer(
    "election.list",
    "an election that is not yet due is not stuck",
    undefined,
    election(ID, { opensAt: days(1) }),
  ),
  asOfficer(
    "election.list",
    "a voting election past its closing time closes on the request",
    undefined,
    election(ID, {
      phase: "voting",
      roll: [],
      closesAt: minutesAgo(1),
      positions: approved,
    }),
  ),
  ...refused("election.list"),
];

const create = (name: string, input: unknown, seed?: Seed) =>
  asOfficer("election.create", name, input, seed);

const board = { title: "Board", positions: ["President"] };

const CREATE: Case[] = [
  create("makes an election with its positions in order", {
    title: "Board 2027",
    positions: ["President", "Treasurer"],
  }),
  create("trims the title and the positions", {
    title: "  Board  ",
    positions: [" President ", "  Chair"],
  }),
  create("takes a schedule and a rule", {
    ...board,
    opensAt: days(1),
    closesAt: days(2),
    minCheckIns: 3,
  }),
  create("an opening time alone", { ...board, opensAt: days(1) }),
  create("a closing time alone", { ...board, closesAt: days(2) }),
  create("null times are none", { ...board, opensAt: null, closesAt: null }),
  create("a second election of the year is its own", board, empty),
  create("a title of 120 characters", {
    title: "a".repeat(120),
    positions: ["President"],
  }),
  // zod 4 counts characters, not UTF-16 units: an emoji is one.
  create("a title of 120 emoji is 120 characters", {
    title: "\u{1F600}".repeat(120),
    positions: ["President"],
  }),
  create("a title of 121 emoji is refused", {
    title: "\u{1F600}".repeat(121),
    positions: ["President"],
  }),
  create("a position of 80 emoji is 80 characters", {
    title: "Board",
    positions: ["\u{1F600}".repeat(80)],
  }),
  create("a blank title is refused", {
    title: "   ",
    positions: ["President"],
  }),
  create("a title over 120 characters is refused", {
    title: "a".repeat(121),
    positions: ["President"],
  }),
  create("no positions is refused", { title: "Board", positions: [] }),
  create("20 positions", { title: "Board", positions: titles(20) }),
  create("21 positions is refused", { title: "Board", positions: titles(21) }),
  create("a blank position is refused", {
    title: "Board",
    positions: ["President", "  "],
  }),
  create("a position of 80 characters", {
    title: "Board",
    positions: ["a".repeat(80)],
  }),
  create("a position over 80 characters is refused", {
    title: "Board",
    positions: ["a".repeat(81)],
  }),
  create("a blank title and no positions are both refused", {
    title: " ",
    positions: [],
  }),
  create("a rule of 50 check-ins", { ...board, minCheckIns: 50 }),
  create("a rule of more than 50 is refused", { ...board, minCheckIns: 51 }),
  create("a rule of none is refused", { ...board, minCheckIns: 0 }),
  create("a closing time that has passed is refused", {
    ...board,
    closesAt: minutesAgo(1),
  }),
  create("closing before opening is refused", {
    ...board,
    opensAt: days(2),
    closesAt: days(1),
  }),
  ...refused("election.create", board),
];

const configure = (name: string, input: object, seed: Seed = empty) =>
  asOfficer("election.configure", name, { electionId: ID, ...input }, seed);

const scheduled = election(ID, {
  opensAt: days(1),
  closesAt: days(2),
  minCheckIns: 2,
});
const votingScheduled = election(ID, {
  phase: "voting",
  roll: [],
  closesAt: days(2),
  positions: approved,
});

const CONFIGURE: Case[] = [
  configure("sets the schedule and the rule", {
    opensAt: days(1),
    closesAt: days(2),
    minCheckIns: 3,
  }),
  configure(
    "changes only the rule and keeps the times",
    { minCheckIns: 5 },
    scheduled,
  ),
  configure(
    "clears the opening time with a null",
    { opensAt: null },
    scheduled,
  ),
  configure(
    "clears both times with a null",
    { opensAt: null, closesAt: null },
    scheduled,
  ),
  configure("leaves everything as it is", {}, scheduled),
  configure("moves the closing time of an election with no opening time", {
    closesAt: days(3),
  }),
  configure(
    "closing before opening is refused",
    { opensAt: days(2), closesAt: days(1) },
    scheduled,
  ),
  configure("a closing time that has passed is refused", {
    closesAt: minutesAgo(1),
  }),
  configure("a rule of none is refused", { minCheckIns: 0 }),
  configure("a rule of more than 50 is refused", { minCheckIns: 51 }),
  configure(
    "while voting the closing time can be extended",
    { closesAt: days(5) },
    votingScheduled,
  ),
  configure(
    "while voting the closing time can be cleared",
    { closesAt: null },
    votingScheduled,
  ),
  configure(
    "while voting the rule is frozen",
    { minCheckIns: 5 },
    votingScheduled,
  ),
  configure(
    "while voting the opening time is frozen",
    { opensAt: days(1) },
    votingScheduled,
  ),
  configure(
    "while voting an opening time that is not set can be cleared",
    { opensAt: null },
    votingScheduled,
  ),
  configure(
    "while voting a closing time that has passed is refused",
    { closesAt: minutesAgo(1) },
    votingScheduled,
  ),
  configure(
    "a closed election's schedule is fixed",
    { closesAt: days(1) },
    closedEmpty,
  ),
  configure(
    "a published election's schedule is fixed",
    { closesAt: days(1) },
    publishedEmpty,
  ),
  asOfficer("election.configure", "an unknown election is not found", {
    electionId: "nope",
    minCheckIns: 2,
  }),
  asOfficer("election.configure", "no election id is refused", {
    electionId: "",
    minCheckIns: 2,
  }),
  ...refused("election.configure", { electionId: ID, minCheckIns: 2 }),
];

const addPosition = (name: string, input: object, seed: Seed = nominating) =>
  asOfficer("election.addPosition", name, { electionId: ID, ...input }, seed);

const ADD: Case[] = [
  addPosition("adds a position after the others", { title: "Secretary" }),
  addPosition("trims the title", { title: "  Secretary  " }),
  addPosition(
    "adds the first position of an election that has none",
    { title: "Chair" },
    election(ID, { positions: [] }),
  ),
  addPosition(
    "a 20th position",
    { title: "Last" },
    election(ID, { positions: positionsOf(19) }),
  ),
  addPosition(
    "a 21st position is refused",
    { title: "Too many" },
    election(ID, { positions: positionsOf(20) }),
  ),
  addPosition(
    "positions are locked once voting opens",
    { title: "Late" },
    votingEmpty,
  ),
  addPosition(
    "positions are locked once closed",
    { title: "Late" },
    closedEmpty,
  ),
  addPosition(
    "positions are locked once published",
    { title: "Late" },
    publishedEmpty,
  ),
  asOfficer(
    "election.addPosition",
    "an unknown election is locked, as the TypeScript says",
    {
      electionId: "nope",
      title: "Late",
    },
  ),
  addPosition("a blank title is refused", { title: "  " }),
  addPosition("a title over 80 characters is refused", {
    title: "a".repeat(81),
  }),
  asOfficer("election.addPosition", "no election id is refused", {
    electionId: "",
    title: "Chair",
  }),
  ...refused("election.addPosition", { electionId: ID, title: "Chair" }),
];

const renamePosition = (name: string, input: object, seed: Seed = nominating) =>
  asOfficer(
    "election.renamePosition",
    name,
    { positionId: TREASURER, ...input },
    seed,
  );

const RENAME: Case[] = [
  renamePosition("renames a position", { title: "Money" }),
  renamePosition("trims the title", { title: "  Money  " }),
  renamePosition("renames a position to the title it has", {
    title: "Treasurer",
  }),
  renamePosition(
    "positions are locked once voting opens",
    { title: "Late" },
    votingEmpty,
  ),
  renamePosition(
    "positions are locked once closed",
    { title: "Late" },
    closedEmpty,
  ),
  renamePosition("an unknown position is not found", {
    positionId: "nope",
    title: "X",
  }),
  renamePosition("a blank title is refused", { title: "" }),
  renamePosition("a title over 80 characters is refused", {
    title: "a".repeat(81),
  }),
  renamePosition("no position id is refused", { positionId: "", title: "X" }),
  ...refused("election.renamePosition", { positionId: TREASURER, title: "X" }),
];

const removePosition = (name: string, input: object, seed: Seed = nominating) =>
  asOfficer(
    "election.removePosition",
    name,
    { positionId: TREASURER, ...input },
    seed,
  );

const REMOVE: Case[] = [
  removePosition("removes a position and the candidates under it", {}),
  removePosition("removes the first position", { positionId: PRESIDENT }),
  removePosition(
    "an election keeps at least one position",
    { positionId: PRESIDENT },
    election(ID, { positions: positionsOf(1) }),
  ),
  removePosition("positions are locked once voting opens", {}, votingEmpty),
  removePosition("positions are locked once published", {}, publishedEmpty),
  removePosition("an unknown position is not found", { positionId: "nope" }),
  removePosition("no position id is refused", { positionId: "" }),
  ...refused("election.removePosition", { positionId: TREASURER }),
];

const review = (name: string, input: object, seed: Seed = nominating) =>
  asOfficer("election.setCandidateStatus", name, input, seed);

const REVIEW: Case[] = [
  review("approves a pending candidate", {
    candidateId: "parity-c-member",
    status: "approved",
  }),
  review("rejects a pending candidate", {
    candidateId: "parity-c-member",
    status: "rejected",
  }),
  review("rejects an approved candidate", {
    candidateId: "parity-c-officer",
    status: "rejected",
  }),
  review("returns a rejected candidate to pending", {
    candidateId: "parity-c-rejected",
    status: "pending",
  }),
  review("sets the status a candidate has", {
    candidateId: "parity-c-officer",
    status: "approved",
  }),
  review("a candidate with no name is logged by email", {
    candidateId: "parity-c-nameless",
    status: "rejected",
  }),
  review(
    "the ballot is locked once voting opens",
    { candidateId: "parity-c-officer", status: "rejected" },
    votingEmpty,
  ),
  review(
    "the ballot is locked once published",
    { candidateId: "parity-c-officer", status: "rejected" },
    publishedEmpty,
  ),
  review("an unknown candidate is not found", {
    candidateId: "nope",
    status: "approved",
  }),
  review("no candidate id is refused", { candidateId: "", status: "approved" }),
  ...refused("election.setCandidateStatus", {
    candidateId: "parity-c-member",
    status: "approved",
  }),
];

const setPhase = (name: string, phase: string, seed: Seed) =>
  asOfficer("election.setPhase", name, { electionId: ID, phase }, seed);

const PHASE: Case[] = [
  setPhase("opens voting and freezes the list", "voting", nominating),
  setPhase("voting cannot open with nobody approved", "voting", empty),
  setPhase("nominating cannot skip to closed", "closed", nominating),
  setPhase("nominating cannot go to published", "published", nominating),
  setPhase(
    "nominating is not a step from nominating",
    "nominating",
    nominating,
  ),
  setPhase(
    "voting goes back to nominating while nobody has voted",
    "nominating",
    votingEmpty,
  ),
  setPhase(
    "voting cannot go back once a vote is cast",
    "nominating",
    votingWithBallots,
  ),
  setPhase("closes voting", "closed", votingEmpty),
  setPhase(
    "closes voting and shuffles the ballots",
    "closed",
    withBallots("voting"),
  ),
  setPhase("voting cannot go to published", "published", votingEmpty),
  setPhase("voting is not a step from voting", "voting", votingEmpty),
  setPhase("publishes the results", "published", closedEmpty),
  setPhase("closed cannot go back to voting", "voting", closedEmpty),
  setPhase("published is final", "voting", publishedEmpty),
  setPhase(
    "published is not a step from published",
    "published",
    publishedEmpty,
  ),
  asOfficer("election.setPhase", "an unknown election is not found", {
    electionId: "nope",
    phase: "voting",
  }),
  asOfficer("election.setPhase", "no election id is refused", {
    electionId: "",
    phase: "voting",
  }),
  ...refused("election.setPhase", { electionId: ID, phase: "voting" }),
];

const exportTally = (name: string, seed: Seed, electionId = ID) =>
  asOfficer("election.exportTally", name, { electionId }, seed);

/**
 * Members who are told. The parity server has no mail account, as the
 * TypeScript side has none here, so each send counts as failed on both sides: the
 * counts of the notice are what is compared, with the members who switched the
 * emails off counted as skipped.
 */
const optedOut =
  (user: string): Seed =>
  async (sql) => {
    await sql`insert into public.buzz_notification_preference ("userId", "electionEmails") values (${user}, false)`;
  };

const ANNOUNCED: Case[] = [
  setPhase(
    "opening voting tells the members on the frozen list",
    "voting",
    all(nominating, checkIns(MEMBER, 1), checkIns(NAMELESS, 1)),
  ),
  setPhase(
    "opening voting skips a member who switched election emails off",
    "voting",
    all(
      nominating,
      checkIns(MEMBER, 1),
      checkIns(NAMELESS, 1),
      optedOut(MEMBER),
    ),
  ),
  setPhase(
    "publishing tells the frozen list",
    "published",
    election(ID, {
      phase: "closed",
      roll: [MEMBER, OFFICER, NAMELESS],
      positions: approved,
    }),
  ),
  setPhase(
    "publishing skips a member who switched election emails off",
    "published",
    all(
      election(ID, {
        phase: "closed",
        roll: [MEMBER, OFFICER, NAMELESS],
        positions: approved,
      }),
      optedOut(OFFICER),
    ),
  ),
  setPhase(
    "closing the polls tells nobody, whoever is on the list",
    "closed",
    withBallots("voting"),
  ),
  setPhase(
    "reopening nominations tells nobody",
    "nominating",
    election(ID, {
      phase: "voting",
      roll: [MEMBER, OFFICER],
      positions: approved,
    }),
  ),
  create(
    "a new election tells the members with a counted check-in",
    board,
    all(checkIns(MEMBER, 1), checkIns(NAMELESS, 2)),
  ),
  create(
    "a new election skips a member who switched election emails off",
    board,
    all(checkIns(MEMBER, 1), checkIns(NAMELESS, 1), optedOut(NAMELESS)),
  ),
];

const TALLY: Case[] = [
  exportTally(
    "exports a closed election's counts, shares and turnout",
    withBallots("closed"),
  ),
  exportTally(
    "exports a published election's counts",
    withBallots("published"),
  ),
  exportTally("an election with no ballots has no shares", closedEmpty),
  exportTally("waits for the close", votingEmpty),
  exportTally("waits for the close: nominating", nominating),
  exportTally("an unknown election is not found", empty, "nope"),
  asOfficer("election.exportTally", "no election id is refused", {
    electionId: "",
  }),
  ...refused("election.exportTally", { electionId: ID }),
];

const remove = (name: string, seed: Seed, electionId = ID) =>
  asOfficer("election.delete", name, { electionId }, seed);

const DELETE: Case[] = [
  remove(
    "deletes an election taking nominations, with its positions and candidates",
    nominating,
  ),
  remove("deletes an election with nothing in it", empty),
  remove("not one that is voting", votingWithBallots),
  remove("not one that is closed", closedEmpty),
  remove("not one that is published", published),
  remove("an unknown election is not found", empty, "nope"),
  asOfficer("election.delete", "no election id is refused", { electionId: "" }),
  ...refused("election.delete", { electionId: ID }),
];

export const CASES: Case[] = [
  ...YEARS,
  ...LIST,
  ...CREATE,
  ...CONFIGURE,
  ...ADD,
  ...RENAME,
  ...REMOVE,
  ...REVIEW,
  ...PHASE,
  ...ANNOUNCED,
  ...TALLY,
  ...DELETE,
];
