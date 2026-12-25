import "server-only";

import { pool } from "@buzz/auth/db";

export type BoardSeat = {
  role: string;
  name?: string;
  /** Who holds the seat; read on the server only, never sent to a browser. */
  userId?: string;
  /** The stored headshot's etag, when the member uploaded one. */
  photoVersion?: string;
};

/**
 * The board as the published elections decided it, the same rule as
 * boardFromResults in sites/backend/internal/rpc/headshot/board.go. It starts
 * from the main election, the newest published one with at least a third as
 * many positions as the largest of the two years before the newest, and applies
 * each later one, oldest first. The main election's titles come first, in its
 * order.
 *
 * A position's seats go to the approved candidates with the most points (their
 * ballots, where there is one seat), with their name and profile photo. Those
 * level across the last seat are all listed. A seat nobody won is open, and so
 * is one whose winner's account was removed: the runner-up does not take it.
 *
 * A title with one seat is as the newest election that has it decided it, so a
 * special election replaces only its own titles. A title with several keeps as
 * many as the most any election gave it: a later election's winners come first,
 * then the earlier holders. Of those, the ones who no longer have officer
 * access give way first, then the ones tied for the last seat. A later election
 * nobody voted in replaces nobody.
 *
 * Null when no election has been published. Plain SQL: the Go backend owns these
 * tables and the web only reads them. Only ballots per candidate are counted;
 * nothing here touches who voted. The web can be deployed before the migration
 * that adds seats and points has run, so both are read through to_jsonb, where a
 * column that is not there yet reads as 1.
 */
export async function boardFromResults(): Promise<BoardSeat[] | null> {
  // The query of BoardElections in sites/backend/db/queries/buzz/headshot.sql.
  const recent = await pool.query<{ id: string }>(
    `with published as (
       select e.id, e."createdAt",
         (select count(*) from buzz_election_position p where p."electionId" = e.id) as positions
       from buzz_election e
       where e.phase = 'published'
     ),
     board_main as (
       select m."createdAt"
       from published m
       where m.positions * 3 >= (
         select max(w.positions) from published w
         where w."createdAt" >= (select max(n."createdAt") from published n) - interval '2 years'
       )
       order by m."createdAt" desc
       limit 1
     )
     select b.id
     from published b
     join board_main on b."createdAt" >= board_main."createdAt"
     order by b."createdAt" desc`,
  );
  const electionIds = recent.rows.map((row) => row.id);
  if (electionIds.length === 0) return null;

  const [positions, results] = await Promise.all([
    pool.query<Position>(
      `select p.id, p.title, p."electionId",
              coalesce((to_jsonb(p) ->> 'seats')::int, 1) as seats
       from buzz_election_position p
       where p."electionId" = any($1)
       order by p."sortOrder" asc`,
      [electionIds],
    ),
    pool.query<Candidate>(
      `select c."positionId" as "positionId",
              u.id as "userId",
              u.name as name,
              bp.etag as "photoVersion",
              u.email like '%@removed.invalid' as removed,
              u.role <> 'MEMBER' as officer,
              coalesce(sum(coalesce((to_jsonb(b) ->> 'points')::int, 1))
                filter (where b.id is not null), 0)::int as votes
       from buzz_election_candidate c
       join buzz_election_position p on p.id = c."positionId"
       join buzz_user u on u.id = c."userId"
       left join buzz_election_ballot b on b."candidateId" = c.id
       left join buzz_board_photo bp on bp."userId" = u.id
       where p."electionId" = any($1) and c.status = 'approved'
       group by c.id, u.id, bp.etag
       order by u.name asc`,
      [electionIds],
    ),
  ]);

  const board = new Map<string, Title>();
  // The main election's titles, then any others, the newest election's first.
  let main: string[] = [];
  let others: string[] = [];
  const oldestFirst = electionIds.toReversed();
  for (const [index, electionId] of oldestFirst.entries()) {
    const here = titlesOf(
      positions.rows.filter((position) => position.electionId === electionId),
      results.rows,
    );
    const added: string[] = [];
    for (const [key, later] of here) {
      const before = board.get(key);
      if (before) apply(before, later);
      else {
        board.set(key, later);
        added.push(key);
      }
    }
    if (index === 0) main = added;
    else others = [...added, ...others];
  }

  return [...main, ...others].flatMap((key) => {
    const { role, seats, holders } = board.get(key)!;
    return [
      ...holders.map((holder) => holder.seat),
      ...Array.from(
        { length: Math.max(0, seats - holders.length) },
        (): BoardSeat => ({ role }),
      ),
    ];
  });
}

type Position = {
  id: string;
  title: string;
  electionId: string;
  seats: number;
};

type Candidate = {
  positionId: string;
  userId: string;
  name: string | null;
  photoVersion: string | null;
  removed: boolean;
  officer: boolean;
  /** Points: ballots, on a position with one seat. */
  votes: number;
};

type Holder = {
  seat: BoardSeat;
  officer: boolean;
  /** Level with more people than there are seats left. */
  tied: boolean;
};

/** The seats of one title. */
type Title = {
  role: string;
  seats: number;
  /** The people, without the open seats. */
  holders: Holder[];
  /** How many seats the ballots of one election spoke for. */
  taken: number;
};

/**
 * The candidates of one position who won a seat or are level for the last one,
 * most points first: flow.Outcomes in
 * sites/backend/internal/election/count.go. Removed accounts are among them,
 * because the seat they won is not passed on.
 */
function winnersOf(seats: number, candidates: Candidate[]) {
  return candidates
    .filter(
      (c) =>
        c.votes > 0 &&
        candidates.filter((other) => other.votes > c.votes).length < seats,
    )
    .sort((a, b) => b.votes - a.votes);
}

/** One election's seats by title, in its order. */
function titlesOf(positions: Position[], results: Candidate[]) {
  const titles = new Map<string, Title>();
  for (const position of positions) {
    const key = position.title.trim().toLowerCase();
    const title = titles.get(key) ?? {
      role: position.title,
      seats: 0,
      holders: [],
      taken: 0,
    };
    titles.set(key, title);
    const candidates = results.filter((row) => row.positionId === position.id);
    const winners = winnersOf(position.seats, candidates);
    title.seats += position.seats;
    title.taken += Math.min(position.seats, winners.length);
    for (const winner of winners) {
      if (winner.removed) continue;
      const above = candidates.filter((c) => c.votes > winner.votes).length;
      const level = winners.filter(
        (c) => c.votes === winner.votes && !c.removed,
      ).length;
      title.holders.push({
        officer: winner.officer,
        tied: level > position.seats - above,
        seat: {
          role: position.title,
          name: winner.name ?? "Officer",
          userId: winner.userId,
          photoVersion: winner.photoVersion ?? undefined,
        },
      });
    }
  }
  return titles;
}

/**
 * A holder's rank for losing their seat to a later winner: higher goes sooner.
 * Officer access counts for more than a tie, because giving it is how officers
 * settle one.
 */
const givesWay = (holder: Holder) =>
  Number(!holder.officer) * 2 + Number(holder.tied);

/** Applies a later election's seats of the same title. */
function apply(title: Title, later: Title) {
  title.seats = Math.max(title.seats, later.seats);
  if (title.seats > 1) {
    if (later.taken === 0) return;
    const won = new Set(later.holders.map((holder) => holder.seat.userId));
    // The sort is stable, so equals keep their order.
    const kept = title.holders
      .filter((holder) => !won.has(holder.seat.userId))
      .sort((a, b) => givesWay(a) - givesWay(b));
    later.holders.push(...kept.slice(0, title.seats - later.taken));
  }
  title.role = later.role;
  title.holders = later.holders;
}
