import "server-only";

import { unstable_cache } from "next/cache";

import { boardFromResults } from "~/data/board-seats";
import { board as handWritten, type BoardMember } from "~/data/content";
import { loadForRender } from "~/lib/render-load";

export const BOARD_TAG = "board";

/** The public URL of a board member's photo. `version` changes with the image, so it can be cached for good. */
function headshotUrl(userId: string, version: string) {
  return `/board/photo/${encodeURIComponent(userId)}?v=${version}`;
}

// Throws on a database error: unstable_cache does not store a throw, so one
// transient failure is not served for the whole revalidate window.
async function fetchBoard(): Promise<BoardMember[] | null> {
  if (!process.env.DATABASE_URL) return null;
  const seats = await boardFromResults();
  if (!seats) return null;
  // Only the member's own uploaded headshot is shown; no one's account
  // avatar is. Without one the row shows their initials.
  return seats.map((seat) => ({
    role: seat.role,
    ...(seat.name ? { name: seat.name } : {}),
    ...(seat.userId && seat.photoVersion
      ? { photo: headshotUrl(seat.userId, seat.photoVersion) }
      : {}),
  }));
}

const loadBoard = unstable_cache(fetchBoard, [BOARD_TAG, "v2"], {
  tags: [BOARD_TAG],
  revalidate: process.env.NODE_ENV === "production" ? 3600 : 60,
});

/**
 * Who the board page lists: the latest published election's winners, or the
 * hand-written list when no election has been published. Throws on a database
 * error (see `loadForRender`): the hand-written list is for "nothing
 * published", not for a blip, which would otherwise replace the elected board
 * on /board and the home page for the revalidate window.
 */
export async function getBoard(): Promise<BoardMember[]> {
  const elected = await loadForRender("board.load", loadBoard, null);
  return elected ?? handWritten;
}
