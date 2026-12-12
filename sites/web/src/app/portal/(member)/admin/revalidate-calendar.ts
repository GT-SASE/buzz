"use server";

import { revalidatePath, updateTag } from "next/cache";

import { requireOfficer } from "~/app/portal/_lib/session";
import { CHAPTER_EVENTS_TAG } from "~/data/chapter-events";

/**
 * Drop the public calendar so an officer's write shows everywhere it is read.
 * The tag reaches every page and route built from the calendar: each event's
 * page and share card, the month views and the sitemap. `updateTag` expires it
 * at once, so the next visitor to any of them waits for a fresh render;
 * `revalidateTag(tag, "max")` would serve that visitor the old page while it
 * refreshed. The paths stay for the pages people open right after saving. The
 * feed is the Go backend's, and the CDN keeps it up to an hour.
 */
export async function revalidatePublicCalendar() {
  await requireOfficer("/portal/admin");
  updateTag(CHAPTER_EVENTS_TAG);
  revalidatePath("/");
  revalidatePath("/events");
  revalidatePath("/sitemap.xml");
}
