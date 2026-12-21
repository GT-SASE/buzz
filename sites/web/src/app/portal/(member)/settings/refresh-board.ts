"use server";

import { updateTag, revalidatePath } from "next/cache";

import { requireSession } from "~/app/portal/_lib/session";
import { BOARD_TAG } from "~/data/board";

/**
 * A new board photo or a takedown changes the public board, so drop its cache.
 * The upload itself is Go's route, which cannot reach Next's cache; the
 * settings page calls this once Go has answered. `updateTag` expires the tag at
 * once, so the next visitor sees the new photo.
 */
export async function refreshBoard() {
  await requireSession("/portal/settings");
  updateTag(BOARD_TAG);
  revalidatePath("/board");
  revalidatePath("/");
}
