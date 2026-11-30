import type { SQL } from "bun";

import { schoolYear } from "../../packages/api/src/terms";
import type { Case, Who } from "./harness";

/**
 * The parity cases of the member side of `election` (the officer's are in
 * `election-officer.ts`, on these seeds). None is `readOnly` and none is in
 * `SHADOW`: `election.current` starts the lazy phase flips, which write (see
 * `NEVER_SHADOW`), and the other three are mutations. So each case also compares
 * the rows it leaves: the election's phase and its audit row, the voter list,
 * the voter and ballot rows, and the rate-limit row.
 *
 * Elections are seeded for the school year it is now, and the times that must
 * have passed or be ahead are taken from the clock; both sides run within
 * seconds of each other. The callers are the users "parity-<who>" (see
 * harness.ts): the member is "Parity Member", the officer "Parity Officer" and
 * the nameless one has no name, which `current` shows as "Member". A ballot is
 * cast for the officer or the nameless member, and none of the cases closes an
 * election that holds ballots, because closing shuffles them into an order of
 * its own and the two sides would write different ones.
 */

export const YEAR = schoolYear(new Date());

export const MEMBER = "parity-member";
export const OFFICER = "parity-officer";
export const NAMELESS = "parity-nameless";

export type Seed = (sql: SQL) => Promise<void>;
export const all =
  (...steps: Seed[]): Seed =>
  async (sql) => {
    for (const step of steps) await step(sql);
  };

export const minutesAgo = (n: number) => new Date(Date.now() - n * 60_000);

/** `n` counted check-ins this school year, each at an event of its own. */
export const checkIns =
  (user: string, n: number): Seed =>
  async (sql) => {
    for (let i = 0; i < n; i++) {
      const [event] = await sql<{ id: string }[]>`
        insert into public.buzz_event (title, "startsAt", "checkInCode", "createdById")
        values (${`GBM ${user} ${i}`}, now(), ${`${user.slice(7)}${i}`}, ${OFFICER}) returning id`;
      await sql`insert into public.buzz_event_check_in ("eventId", "userId", "pointsEarned")
        values (${event!.id}, ${user}, 10)`;
    }
  };

export type Position = {
  id: string;
  title: string;
  /** `[id, user, status]` */
  candidates?: [string, string, string][];
};

export const PRESIDENT = "parity-pos-1";
export const TREASURER = "parity-pos-2";

type Options = {
  title?: string;
  year?: string;
  phase?: string;
  minCheckIns?: number;
  opensAt?: Date;
  closesAt?: Date;
  /** The voter list, which is frozen once voting opens. */
  roll?: string[];
  positions?: Position[];
  /** Elections come newest first. */
  createdAt?: string;
};

export const election =
  (id: string, o: Options = {}): Seed =>
  async (sql) => {
    const frozen = o.roll ? new Date() : null;
    await sql`insert into public.buzz_election (id, year, title, phase, "opensAt", "closesAt", "minCheckIns", "rollFrozenAt", "createdAt")
      values (${id}, ${o.year ?? YEAR}, ${o.title ?? "Board"}, ${o.phase ?? "nominating"}, ${o.opensAt ?? null}, ${o.closesAt ?? null}, ${o.minCheckIns ?? 1}, ${frozen}, ${o.createdAt ?? "2026-09-01T00:00:00Z"})`;
    const positions = o.positions ?? [{ id: PRESIDENT, title: "President" }];
    for (const [sortOrder, p] of positions.entries()) {
      await sql`insert into public.buzz_election_position (id, "electionId", title, "sortOrder")
        values (${p.id}, ${id}, ${p.title}, ${sortOrder})`;
      for (const [candidate, user, status] of p.candidates ?? []) {
        await sql`insert into public.buzz_election_candidate (id, "positionId", "userId", statement, status)
          values (${candidate}, ${p.id}, ${user}, ${`${user} for ${p.title}`}, ${status})`;
      }
    }
    for (const user of o.roll ?? []) {
      await sql`insert into public.buzz_election_roll ("electionId", "userId") values (${id}, ${user})`;
    }
  };

/** A ballot on the position: the voter row and the choice, written apart. */
export const cast =
  (
    electionId: string,
    position: string,
    voter: string,
    candidate: string,
  ): Seed =>
  async (sql) => {
    await sql`insert into public.buzz_election_voter ("electionId", "positionId", "voterId")
      values (${electionId}, ${position}, ${voter})`;
    await sql`insert into public.buzz_election_ballot ("positionId", "candidateId")
      values (${position}, ${candidate})`;
  };

export const ID = "parity-el";

/**
 * Taking nominations: the officer and the nameless member are approved for a
 * position each, the member's own candidacy is pending, and a third is rejected.
 */
export const nominating = election(ID, {
  positions: [
    {
      id: PRESIDENT,
      title: "President",
      candidates: [
        ["parity-c-officer", OFFICER, "approved"],
        ["parity-c-member", MEMBER, "pending"],
      ],
    },
    {
      id: TREASURER,
      title: "Treasurer",
      candidates: [
        ["parity-c-nameless", NAMELESS, "approved"],
        ["parity-c-rejected", OFFICER, "rejected"],
      ],
    },
  ],
});

/** Open for nominations, with a position and nobody running. */
export const empty = election(ID);

export const approved: Position[] = [
  {
    id: PRESIDENT,
    title: "President",
    candidates: [
      ["parity-c-officer", OFFICER, "approved"],
      ["parity-c-pending", NAMELESS, "pending"],
    ],
  },
  {
    id: TREASURER,
    title: "Treasurer",
    candidates: [["parity-c-nameless", NAMELESS, "approved"]],
  },
];

/** Voting is open: the member is on the frozen list, and nobody has voted. */
export const voting = election(ID, {
  phase: "voting",
  roll: [MEMBER, OFFICER],
  positions: approved,
});

/** Voting with a ballot already cast, so counts exist and must not show. */
export const votingWithBallots = all(
  voting,
  cast(ID, PRESIDENT, OFFICER, "parity-c-officer"),
  cast(ID, PRESIDENT, MEMBER, "parity-c-officer"),
);

/** The results are out: two for the officer, one for the nameless, none for the treasurer. */
export const published = all(
  election(ID, {
    phase: "published",
    roll: [MEMBER, OFFICER, NAMELESS],
    positions: approved,
  }),
  cast(ID, PRESIDENT, OFFICER, "parity-c-officer"),
  cast(ID, PRESIDENT, NAMELESS, "parity-c-officer"),
  cast(ID, TREASURER, OFFICER, "parity-c-nameless"),
);

export const call = (
  path: string,
  as: Who,
  name: string,
  more: Partial<Case> = {},
): Case => ({ name: `${path}: ${name}`, path, as, ...more });

const nominate = (name: string, input: unknown, seed?: Seed) =>
  call("election.nominate", "member", name, {
    input,
    ...(seed ? { seed } : {}),
  });

const withdraw = (name: string, candidateId: string, seed?: Seed) =>
  call("election.withdrawNomination", "member", name, {
    input: { candidateId },
    ...(seed ? { seed } : {}),
  });

const vote = (name: string, input: unknown, seed?: Seed) =>
  call("election.vote", "member", name, {
    input,
    ...(seed ? { seed } : {}),
  });

const forOfficer = { positionId: PRESIDENT, candidateId: "parity-c-officer" };

export const CASES: Case[] = [
  call("election.current", "member", "no elections this school year"),
  call(
    "election.current",
    "member",
    "another school year's election is not listed",
    {
      seed: election(ID, { year: "2019-2020" }),
    },
  ),
  call("election.current", "member", "an election taking nominations", {
    seed: nominating,
  }),
  call(
    "election.current",
    "member",
    "enough check-ins to be eligible before voting opens",
    {
      seed: all(checkIns(MEMBER, 2), election(ID, { minCheckIns: 2 })),
    },
  ),
  call("election.current", "member", "too few check-ins to be eligible", {
    seed: all(checkIns(MEMBER, 1), election(ID, { minCheckIns: 2 })),
  }),
  call(
    "election.current",
    "member",
    "voting: the frozen list decides and no count shows",
    {
      seed: votingWithBallots,
    },
  ),
  call(
    "election.current",
    "nameless",
    "voting: a member off the frozen list is not eligible",
    {
      seed: all(voting, checkIns(NAMELESS, 3)),
    },
  ),
  call("election.current", "member", "closed: counts still hidden", {
    seed: all(
      election(ID, {
        phase: "closed",
        roll: [MEMBER, OFFICER],
        positions: approved,
      }),
      cast(ID, PRESIDENT, OFFICER, "parity-c-officer"),
    ),
  }),
  call("election.current", "member", "published: counts show", {
    seed: published,
  }),
  call(
    "election.current",
    "nameless",
    "published: a member who voted on one position",
    {
      seed: published,
    },
  ),
  call("election.current", "member", "a due election opens on the request", {
    seed: all(
      checkIns(MEMBER, 1),
      election(ID, { opensAt: minutesAgo(1), positions: approved }),
    ),
  }),
  call(
    "election.current",
    "member",
    "a due election with nobody approved stays as it is",
    {
      seed: election(ID, { opensAt: minutesAgo(1) }),
    },
  ),
  call(
    "election.current",
    "member",
    "a voting election past its closing time closes on the request",
    {
      seed: election(ID, {
        phase: "voting",
        roll: [MEMBER],
        closesAt: minutesAgo(1),
        positions: approved,
      }),
    },
  ),
  call("election.current", "anonymous", "no session cookie is refused"),

  nominate(
    "puts the member forward as pending",
    { positionId: PRESIDENT, statement: "  I will run great GBMs.  " },
    empty,
  ),
  nominate(
    "a second nomination for the position is a conflict",
    { positionId: PRESIDENT, statement: "again" },
    nominating,
  ),
  nominate(
    "another position is its own nomination",
    { positionId: TREASURER, statement: "Spreadsheets." },
    nominating,
  ),
  nominate(
    "nominations are closed once voting opens",
    { positionId: PRESIDENT, statement: "late" },
    election(ID, { phase: "voting", roll: [OFFICER] }),
  ),
  nominate(
    "nominations are closed once the election is over",
    { positionId: PRESIDENT, statement: "late" },
    election(ID, { phase: "published" }),
  ),
  nominate(
    "an unknown position is not found",
    { positionId: "nope", statement: "Hi" },
    empty,
  ),
  nominate(
    "a blank statement is refused",
    { positionId: PRESIDENT, statement: "   " },
    empty,
  ),
  nominate(
    "a statement of 1000 characters is kept",
    {
      positionId: PRESIDENT,
      statement: ` ${"x".repeat(1000)} `,
    },
    empty,
  ),
  nominate(
    "a statement over 1000 characters is refused",
    {
      positionId: PRESIDENT,
      statement: "x".repeat(1001),
    },
    empty,
  ),
  // zod 4 counts a string's limits in code points: an emoji is 1, though
  // JavaScript's `.length` says 2.
  nominate(
    "1000 emoji are kept, though they are 2000 UTF-16 units",
    { positionId: PRESIDENT, statement: ` ${"😀".repeat(1000)} ` },
    empty,
  ),
  nominate(
    "1001 emoji are refused",
    { positionId: PRESIDENT, statement: "😀".repeat(1001) },
    empty,
  ),
  nominate("no position id", { positionId: "", statement: "Hi" }, empty),
  call("election.nominate", "anonymous", "no session cookie is refused", {
    input: { positionId: PRESIDENT, statement: "Hi" },
  }),

  withdraw("takes the member's candidacy back", "parity-c-member", nominating),
  withdraw(
    "another member's candidacy is not found",
    "parity-c-officer",
    nominating,
  ),
  withdraw("an unknown candidacy is not found", "nope", nominating),
  withdraw(
    "a candidacy cannot be withdrawn once voting opens",
    "parity-c-member",
    election(ID, {
      phase: "voting",
      roll: [OFFICER],
      positions: [
        {
          id: PRESIDENT,
          title: "President",
          candidates: [
            ["parity-c-officer", OFFICER, "approved"],
            ["parity-c-member", MEMBER, "approved"],
          ],
        },
      ],
    }),
  ),
  withdraw("no candidacy id", "", nominating),
  call(
    "election.withdrawNomination",
    "anonymous",
    "no session cookie is refused",
    {
      input: { candidateId: "parity-c-member" },
    },
  ),

  vote("casts a ballot", forOfficer, voting),
  vote(
    "a second vote on the position is a conflict",
    forOfficer,
    all(voting, cast(ID, PRESIDENT, MEMBER, "parity-c-officer")),
  ),
  vote(
    "another position is its own ballot",
    { positionId: TREASURER, candidateId: "parity-c-nameless" },
    all(voting, cast(ID, PRESIDENT, MEMBER, "parity-c-officer")),
  ),
  vote(
    "a member off the frozen list is refused",
    forOfficer,
    election(ID, { phase: "voting", roll: [OFFICER], positions: approved }),
  ),
  vote(
    "a candidate who is not approved is not on the ballot",
    { positionId: PRESIDENT, candidateId: "parity-c-pending" },
    voting,
  ),
  vote(
    "a candidate of another position is not on the ballot",
    { positionId: PRESIDENT, candidateId: "parity-c-nameless" },
    voting,
  ),
  vote(
    "an unknown candidate is not on the ballot",
    { positionId: PRESIDENT, candidateId: "nope" },
    voting,
  ),
  vote(
    "an unknown position is not found",
    { positionId: "nope", candidateId: "parity-c-officer" },
    voting,
  ),
  vote("voting is not open while nominating", forOfficer, nominating),
  vote(
    "voting is not open once closed",
    forOfficer,
    election(ID, { phase: "closed", roll: [MEMBER], positions: approved }),
  ),
  vote(
    "a ballot after the closing time is refused and closes the election",
    forOfficer,
    election(ID, {
      phase: "voting",
      roll: [MEMBER],
      closesAt: minutesAgo(1),
      positions: approved,
    }),
  ),
  vote(
    "a due election opens and the ballot counts",
    forOfficer,
    all(
      checkIns(MEMBER, 1),
      election(ID, { opensAt: minutesAgo(1), positions: approved }),
    ),
  ),
  vote("no ids", { positionId: "", candidateId: "" }, voting),
  call("election.vote", "anonymous", "no session cookie is refused", {
    input: forOfficer,
  }),
];
