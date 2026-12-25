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
 * each later one, oldest first. A title keeps as many seats as the main election
 * gave it, or more if a later one has more. The seats a later election fills
 * come first, then the earlier holders of that title in order, those who still
 * have officer access before those who do not. The main election's titles come
 * first, in its order.
 *
 * A position goes to the approved candidate with the most ballots (everyone
 * tied at the top shares the seat), with their name and profile photo. One
 * nobody voted in is an open seat, and in a later election replaces no one. One
 * whose winner's account was removed is open too: neither the runner-up nor the
 * holder they replaced takes it. Null when no election has been published.
 * Plain SQL: the Go backend owns these tables and the web only reads them. Only
 * ballots per candidate are counted; nothing here touches who voted.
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
      officer: boolean;
      votes: number;
    }>(
      `select c."positionId" as "positionId",
              u.id as "userId",
              u.name as name,
              bp.etag as "photoVersion",
              u.email like '%@removed.invalid' as removed,
              u.role <> 'MEMBER' as officer,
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

  // One position as its ballots filled it: its holder, several who tie, or one
  // open seat.
  const postOf = (position: { id: string; title: string }) => {
    const here = results.rows.filter((row) => row.positionId === position.id);
    const top = Math.max(0, ...here.map((row) => row.votes));
    const winners =
      top > 0 ? here.filter((row) => row.votes === top && !row.removed) : [];
    const seats: BoardSeat[] = winners.map((winner) => ({
      role: position.title,
      name: winner.name ?? "Officer",
      userId: winner.userId,
      photoVersion: winner.photoVersion ?? undefined,
    }));
    return {
      seats: seats.length > 0 ? seats : [{ role: position.title }],
      officer: winners.some((winner) => winner.officer),
      /** Whether anyone got a ballot, their account still there or not. */
      won: top > 0,
    };
  };
  type Post = ReturnType<typeof postOf>;
  const holds = (post: Post) => post.seats.some((seat) => seat.userId);

  const board = new Map<string, Post[]>();
  const size = new Map<string, number>();
  // Oldest first, the main election, so that each later one takes over from
  // what stands.
  for (const electionId of electionIds.toReversed()) {
    const here = new Map<string, Post[]>();
    for (const position of positions.rows) {
      if (position.electionId !== electionId) continue;
      const title = position.title.trim().toLowerCase();
      here.set(title, [...(here.get(title) ?? []), postOf(position)]);
    }
    for (const [title, posts] of here) {
      const standing = board.get(title);
      const seats = Math.max(size.get(title) ?? 0, posts.length);
      size.set(title, seats);
      if (!standing) {
        board.set(title, posts);
        continue;
      }
      const filled = posts.filter((post) => post.won);
      if (filled.length === 0) continue;
      // Those who still have officer access stay first; the sort is stable.
      const earlier = standing
        .filter(holds)
        .sort((a, b) => Number(b.officer) - Number(a.officer));
      board.set(title, [
        ...filled.filter(holds),
        ...earlier.slice(0, seats - filled.length),
        // A removed winner's seat, open, after the held ones.
        ...filled.filter((post) => !holds(post)),
      ]);
    }
  }
  return [...board].flatMap(([title, posts]) => [
    ...posts.flatMap((post) => post.seats),
    ...Array.from(
      { length: (size.get(title) ?? 0) - posts.length },
      (): BoardSeat => ({ role: posts[0]?.seats[0]?.role ?? title }),
    ),
  ]);
}
