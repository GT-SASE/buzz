"use server";

import { revalidatePath, updateTag } from "next/cache";

import { requireOfficer } from "~/app/portal/_lib/session";
import { ANNOUNCEMENT_TAG } from "~/data/announcement";

/**
 * Drop the cached banner and every prerendered public page that carries it, so
 * an officer's save shows on the site on the next visit instead of at the end
 * of the cache window. `updateTag` expires the banner at once:
 * `revalidateTag(tag, "max")` would show the next visitor the old one while it
 * refreshed.
 */
export async function revalidateAnnouncement() {
  await requireOfficer("/portal/admin/announcement");
  updateTag(ANNOUNCEMENT_TAG);
  revalidatePath("/", "layout");
}
