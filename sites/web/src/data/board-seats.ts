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
 * The board as the latest published election decided it: for each position,
 * the approved candidate with the most ballots (everyone tied at the top
 * shares the seat), with their name and profile photo. A position nobody voted
 * in is an open seat, and so is one whose winner's account was removed: the
 * runner-up does not take it. Null when no election has been published. Plain SQL:
 * the Go backend owns these tables and the web only reads them. Only ballots
 * per candidate are counted; nothing here touches who voted.
 */
export async function boardFromResults(): Promise<BoardSeat[] | null> {
  const latest = await pool.query<{ id: string }>(
    `select id from buzz_election
     where phase = 'published'
     order by year desc, "createdAt" desc
     limit 1`,
  );
  const electionId = latest.rows[0]?.id;
  if (!electionId) return null;

  const [positions, results] = await Promise.all([
    pool.query<{ id: string; title: string }>(
      `select id, title from buzz_election_position
       where "electionId" = $1
       order by "sortOrder" asc`,
      [electionId],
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
       where p."electionId" = $1 and c.status = 'approved'
       group by c.id, u.id, bp.etag
       order by u.name asc`,
      [electionId],
    ),
  ]);

  const seats: BoardSeat[] = [];
  for (const position of positions.rows) {
    const here = results.rows.filter((row) => row.positionId === position.id);
    const top = Math.max(0, ...here.map((row) => row.votes));
    const winners =
      top > 0 ? here.filter((row) => row.votes === top && !row.removed) : [];
    if (winners.length === 0) {
      seats.push({ role: position.title });
      continue;
    }
    for (const winner of winners) {
      seats.push({
        role: position.title,
        name: winner.name ?? "Officer",
        userId: winner.userId,
        photoVersion: winner.photoVersion ?? undefined,
      });
    }
  }
  return seats;
}
