import { revalidatePath, revalidateTag } from "next/cache";
import type { NextRequest } from "next/server";

import { auth } from "@buzz/auth";
import { BOARD_TAG } from "~/data/board";
import { processHeadshot } from "~/lib/headshot";
import { goBackend, goFailure } from "~/rpc/upload";
import { jsonError, sameOriginRejection } from "~/app/api/_lib/http";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

/** Go's own sentence for an election table that is not there yet. */
const NOT_READY = "Board photos are not ready yet.";

/** The words of a session Go no longer accepts, and the one sentence it passes on. */
const GO_MESSAGES = {
  signIn: "Sign in to add a photo.",
  notReady: [NOT_READY],
};

/** A new photo or a takedown changes the public board, so drop its cache. */
function refreshBoard() {
  revalidateTag(BOARD_TAG, "max");
  revalidatePath("/board");
  revalidatePath("/");
}

/** The signed-in member, once the request is known to be from this site. */
async function signedIn(
  req: NextRequest,
): Promise<{ userId: string } | { response: Response }> {
  const rejected = sameOriginRejection(req);
  if (rejected) return { response: rejected };

  const session = await auth();
  if (!session?.user) {
    return { response: jsonError("Sign in to add a photo.", 401) };
  }
  return { userId: session.user.id };
}

/**
 * Upload or replace your own photo. The request is from this site, then the
 * member is signed in, then Go checks the seat and counts the upload (a file
 * sharp refuses still counts), then sharp, which is the real gate on the image,
 * then Go stores the WebP. Go's upload takes no token of its own, so this route
 * takes none either.
 */
export async function POST(req: NextRequest) {
  const member = await signedIn(req);
  if ("response" in member) return member.response;

  try {
    const { headshot } = goBackend(req.headers.get("cookie"));
    await headshot.reserveUpload({});

    // A body that is not a form, or is cut short, is a request with no file.
    const form = await req.formData().catch(() => null);
    const file = form?.get("file");
    if (!(file instanceof File)) {
      return jsonError("Choose an image to upload.", 400);
    }
    const processed = await processHeadshot(
      new Uint8Array(await file.arrayBuffer()),
    );
    if ("error" in processed) return jsonError(processed.error, 400);

    const stored = await headshot.upload({ photo: processed.webp });
    refreshBoard();
    return Response.json({ version: stored.version });
  } catch (error) {
    return goFailure(error, GO_MESSAGES);
  }
}

/** Remove your own photo. */
export async function DELETE(req: NextRequest) {
  const member = await signedIn(req);
  if ("response" in member) return member.response;
  try {
    const { headshot } = goBackend(req.headers.get("cookie"));
    await headshot.removeMine({});
  } catch (error) {
    return goFailure(error, GO_MESSAGES);
  }
  refreshBoard();
  return Response.json({ removed: true });
}
