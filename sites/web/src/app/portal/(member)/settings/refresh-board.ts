"use server";

import { updateTag, revalidatePath } from "next/cache";

import { HeadshotService } from "@buzz/contract/gen/buzz/v1/headshot_pb";

import { requireSession } from "~/app/portal/_lib/session";
import { BOARD_TAG } from "~/data/board";
import { load } from "~/rpc/server";

/**
 * A new board photo or a takedown changes the public board, so drop its cache.
 * The upload itself is Go's route, which cannot reach Next's cache; the
 * settings page calls this once Go has answered. `updateTag` expires the tag at
 * once, so the next visitor sees the new photo.
 *
 * Any Google account can sign in, so a session is not enough: expiring the
 * cache makes the next public visit a database render, and a loop of calls
 * would keep it so. Only a member who holds a current board seat, which is who
 * can have changed the board, expires it. For anyone else, or when Go cannot
 * say, it does nothing and says nothing, since the upload it follows has
 * already succeeded.
 */
export async function refreshBoard() {
  await requireSession("/portal/settings");
  try {
    const { roles } = await load(HeadshotService.method.mine, {});
    if (roles.length === 0) return;
  } catch {
    return;
  }
  updateTag(BOARD_TAG);
  revalidatePath("/board");
  revalidatePath("/");
}
