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
 * boardFromResults in sites/backend/internal/rpc/headshot/board.go. The main
 * election is merged with those published after it: each position, by its
 * title, is as the newest election that has it decided it, so a special
 * election replaces only its own seats. The main one is the newest published
 * election with at least a third as many positions as the largest of the two
 * years before the newest, and its positions come first, in its order.
 *
 * A position goes to the approved candidate with the most ballots (everyone
 * tied at the top shares the seat), with their name and profile photo. One
 * nobody voted in is an open seat, and so is one whose winner's account was
 * removed: the runner-up does not take it. Null when no election has been
 * published. Plain SQL: the Go backend owns these tables and the web only reads
 * them. Only ballots per candidate are counted; nothing here touches who voted.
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
    pool.query<{ id: string; title: string; electionId: string }>(
      `select id, title, "electionId" from buzz_election_position
       where "electionId" = any($1)
       order by "sortOrder" asc`,
      [electionIds],
    ),
    pool.query<{
      positionId: string;
      userId: string;
      name: string | null;
      photoVersion: string | null;
      removed: boolean;
      votes: number;
    }>(
      `select c."positionId" as "positionId",
              u.id as "userId",
              u.name as name,
              bp.etag as "photoVersion",
              u.email like '%@removed.invalid' as removed,
              count(b.id)::int as votes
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

  const seatsOf = (position: { id: string; title: string }): BoardSeat[] => {
    const here = results.rows.filter((row) => row.positionId === position.id);
    const top = Math.max(0, ...here.map((row) => row.votes));
    const winners =
      top > 0 ? here.filter((row) => row.votes === top && !row.removed) : [];
    if (winners.length === 0) return [{ role: position.title }];
    return winners.map((winner) => ({
      role: position.title,
      name: winner.name ?? "Officer",
      userId: winner.userId,
      photoVersion: winner.photoVersion ?? undefined,
    }));
  };

  // Newest first, so the first election that has a title decides it.
  const decided = new Map<string, BoardSeat[]>();
  // The titles of the oldest of these, the main election, end up in first.
  let first: string[] = [];
  for (const electionId of electionIds) {
    const here = new Map<string, BoardSeat[]>();
    for (const position of positions.rows) {
      if (position.electionId !== electionId) continue;
      const title = position.title.trim().toLowerCase();
      here.set(title, [...(here.get(title) ?? []), ...seatsOf(position)]);
    }
    first = [...here.keys()];
    for (const [title, seats] of here) {
      if (!decided.has(title)) decided.set(title, seats);
    }
  }
  return [...new Set([...first, ...decided.keys()])].flatMap(
    (title) => decided.get(title) ?? [],
  );
}
