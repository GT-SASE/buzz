"use server";

import { revalidatePath, updateTag } from "next/cache";

import { requireOfficer } from "~/app/portal/_lib/session";
import { SITE_CONTENT_TAG } from "~/data/site-content";

/**
 * Drop the cached sections and every prerendered public page, so an officer's
 * save shows on the next visit. Every page, as the footer carries the links and
 * the packet. `updateTag` expires at once, as for the banner.
 */
export async function revalidateSiteContent() {
  await requireOfficer("/portal/admin/site-content");
  updateTag(SITE_CONTENT_TAG);
  revalidatePath("/", "layout");
}
