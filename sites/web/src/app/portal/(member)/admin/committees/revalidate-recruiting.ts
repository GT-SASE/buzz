"use server";

import { revalidatePath, updateTag } from "next/cache";

import { requireOfficer } from "~/app/portal/_lib/session";
import { COMMITTEE_RECRUITING_TAG } from "~/data/committee-recruiting";

/**
 * Drop the cached cycle so /join and the portal pick up an officer's change.
 * `updateTag` expires it at once: `revalidateTag(tag, "max")` would show the
 * next visitor the old cycle while it refreshed.
 */
export async function revalidateCommitteeRecruiting() {
  await requireOfficer("/portal/admin/committees");
  updateTag(COMMITTEE_RECRUITING_TAG);
  revalidatePath("/join");
  revalidatePath("/website-team");
  revalidatePath("/portal");
}
