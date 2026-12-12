"use server";

import { revalidatePath, updateTag } from "next/cache";

import { requireOfficer } from "~/app/portal/_lib/session";
import { BOARD_TAG } from "~/data/board";

/**
 * Publishing results changes who the public board lists, so drop its cache.
 * `updateTag` expires it at once: `revalidateTag(tag, "max")` would show the
 * next visitor the old board while it refreshed.
 */
export async function revalidateBoard() {
  await requireOfficer("/portal/admin");
  updateTag(BOARD_TAG);
  revalidatePath("/board");
  revalidatePath("/");
}
