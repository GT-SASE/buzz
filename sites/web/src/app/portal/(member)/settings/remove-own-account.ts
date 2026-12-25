"use server";

import { signOut } from "@buzz/auth";
import { revalidatePath, updateTag } from "next/cache";

import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";

import { requireSession } from "~/app/portal/_lib/session";
import { BOARD_TAG } from "~/data/board";
import { errorText } from "~/rpc/errors";
import { load } from "~/rpc/server";

/**
 * Removes the signed-in member's account and signs them out. A server action, so
 * that the sign-out cookie and the public board's cache go with it. Returns what
 * to show when Go refuses; on success it redirects. Go checks the confirmation
 * and who is asking.
 */
export async function removeOwnAccount(
  _: string | null,
  form: FormData,
): Promise<string | null> {
  await requireSession("/portal/settings");
  const typed = form.get("confirm");
  try {
    // `load` is the server's way to make one call as this request's member.
    await load(MemberService.method.removeSelf, {
      confirm: typeof typed === "string" ? typed : "",
    });
  } catch (error) {
    return errorText(error);
  }
  // A seat they held on the public board is open now.
  updateTag(BOARD_TAG);
  revalidatePath("/board");
  revalidatePath("/");
  await signOut({ redirectTo: "/" });
  return null;
}
