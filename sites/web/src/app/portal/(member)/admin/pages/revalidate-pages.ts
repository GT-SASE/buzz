"use server";

import { revalidatePath, updateTag } from "next/cache";

import { requireOfficer } from "~/app/portal/_lib/session";
import { PAGES_TAG } from "~/data/pages";
import { isValidPageSlug } from "~/lib/page-slug";

/**
 * Drop the cached pages so an edit, publish, or delete shows on /{slug}, its
 * share image and the sitemap at once. `updateTag` expires the tag, so the
 * next visitor gets a fresh render; `revalidateTag(tag, "max")` would serve the
 * old one while it refreshed, and the paths cover only `/{slug}` itself.
 */
export async function revalidatePages(slugs: string[]) {
  await requireOfficer("/portal/admin/pages");
  updateTag(PAGES_TAG);
  revalidatePath("/sitemap.xml");
  for (const slug of new Set(slugs)) {
    if (isValidPageSlug(slug)) revalidatePath(`/${slug}`);
  }
}
