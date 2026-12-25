import { toJson } from "@bufbuild/protobuf";
import {
  ListValueSchema,
  timestampFromDate,
  type ListValue,
} from "@bufbuild/protobuf/wkt";
import {
  CandidateOutcome,
  CandidateStatus,
  ElectionPhase,
  type ElectionServiceCurrentResponse,
  type ElectionServiceListResponse,
  type ElectionServiceListResponse_Election,
} from "@buzz/contract/gen/buzz/v1/election_pb";

import { dateOrNull } from "./events";

/**
 * The election pages' plain shapes, as the tRPC procedures returned them (see
 * the note in `events.ts`): a `Timestamp` is a `Date`, an unset field is `null`,
 * an enum is its lowercase word.
 */

export type Phase = "nominating" | "voting" | "closed" | "published";
export type Status = "pending" | "approved" | "rejected";

const phases: Partial<Record<ElectionPhase, Phase>> = {
  [ElectionPhase.NOMINATING]: "nominating",
  [ElectionPhase.VOTING]: "voting",
  [ElectionPhase.CLOSED]: "closed",
  [ElectionPhase.PUBLISHED]: "published",
};

const statuses: Partial<Record<CandidateStatus, Status>> = {
  [CandidateStatus.PENDING]: "pending",
  [CandidateStatus.APPROVED]: "approved",
  [CandidateStatus.REJECTED]: "rejected",
};

// Go decides who won (flow.Outcomes); the pages only say it.
const outcomes: Partial<Record<CandidateOutcome, "won" | "tied">> = {
  [CandidateOutcome.WON]: "won",
  [CandidateOutcome.TIED]: "tied",
};

/** The badge on a candidate who won a seat, or is level for the last one. */
export const outcomeLabel = (
  outcome: "won" | "tied",
  won: string,
  seats: number,
) => {
  if (outcome === "won") return won;
  return seats > 1 ? "Tied for the last seat" : "Tied";
};

// An election Go answers with no phase is not one the page can draw. The rest of
// the answer is still shown, as the oldest phase, rather than throwing.
const phaseOf = (phase: ElectionPhase): Phase => phases[phase] ?? "nominating";
const statusOf = (status: CandidateStatus): Status =>
  statuses[status] ?? "pending";

export const phaseEnum = (phase: Phase): ElectionPhase =>
  ({
    nominating: ElectionPhase.NOMINATING,
    voting: ElectionPhase.VOTING,
    closed: ElectionPhase.CLOSED,
    published: ElectionPhase.PUBLISHED,
  })[phase];

export const statusEnum = (status: "approved" | "rejected"): CandidateStatus =>
  status === "approved" ? CandidateStatus.APPROVED : CandidateStatus.REJECTED;

/** The member's own view of this school year's elections. */
export function currentElections(answer: ElectionServiceCurrentResponse) {
  return {
    year: answer.year,
    checkIns: answer.checkIns,
    elections: answer.elections.map((election) => ({
      id: election.id,
      title: election.title,
      phase: phaseOf(election.phase),
      opensAt: dateOrNull(election.opensAt),
      closesAt: dateOrNull(election.closesAt),
      minCheckIns: election.minCheckIns,
      rollFrozen: election.rollFrozen,
      eligible: election.eligible,
      positions: election.positions.map((position) => ({
        id: position.id,
        title: position.title,
        // A backend from before this field answers 0.
        seats: position.seats || 1,
        candidates: position.candidates.map((candidate) => ({
          id: candidate.id,
          name: candidate.name,
          statement: candidate.statement,
          votes: candidate.votes ?? null,
          outcome: outcomes[candidate.outcome] ?? null,
        })),
        mine: position.mine
          ? {
              id: position.mine.id,
              status: statusOf(position.mine.status),
              statement: position.mine.statement,
            }
          : null,
        voted: position.voted,
      })),
    })),
  };
}
export type CurrentElections = ReturnType<typeof currentElections>;

const adminElection = (election: ElectionServiceListResponse_Election) => ({
  id: election.id,
  year: election.year,
  title: election.title,
  phase: phaseOf(election.phase),
  opensAt: dateOrNull(election.opensAt),
  closesAt: dateOrNull(election.closesAt),
  minCheckIns: election.minCheckIns,
  rollFrozenAt: dateOrNull(election.rollFrozenAt),
  stuck: election.stuck ?? null,
  rollSize: election.rollSize ?? null,
  positions: election.positions.map((position) => ({
    id: position.id,
    title: position.title,
    seats: position.seats || 1,
    voters: position.voters,
    candidates: position.candidates.map((candidate) => ({
      id: candidate.id,
      name: candidate.name ?? null,
      email: candidate.email,
      statement: candidate.statement,
      status: statusOf(candidate.status),
      votes: candidate.votes ?? null,
      outcome: outcomes[candidate.outcome] ?? null,
    })),
  })),
});

/** One school year's elections as an officer sees them. */
export const adminElections = (answer: ElectionServiceListResponse) =>
  answer.elections.map(adminElection);
export type AdminElection = ReturnType<typeof adminElections>[number];

/** The school years that have an election. */
export const electionYears = (answer: { years: string[] }) => answer.years;

/**
 * A schedule field: the time, or the switch that clears it. Go keeps a time that
 * is left out, and refuses a time sent together with its switch.
 */
export function opensAtField(date: Date | null) {
  return date && !Number.isNaN(date.getTime())
    ? { opensAt: timestampFromDate(date) }
    : { clearOpensAt: true };
}

export function closesAtField(date: Date | null) {
  return date && !Number.isNaN(date.getTime())
    ? { closesAt: timestampFromDate(date) }
    : { clearClosesAt: true };
}

/** The tally's rows for the CSV: text cells, and the vote counts as numbers. */
export function tallyRows(rows: ListValue[]): (string | number | null)[][] {
  return rows.map((row) =>
    toJson(ListValueSchema, row).map((cell) =>
      typeof cell === "string" || typeof cell === "number" ? cell : null,
    ),
  );
}
