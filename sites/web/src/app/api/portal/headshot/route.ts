import { eq } from "drizzle-orm";
import { revalidatePath, revalidateTag } from "next/cache";
import type { NextRequest } from "next/server";

import {
  boardFromResults,
  goBackend,
  goFailure,
  HEADSHOT_UPLOAD_LIMIT,
  isUndefinedTable,
  servedByGo,
  takeToken,
} from "@buzz/api";
import { auth } from "@buzz/auth";
import { boardPhotos, db } from "@buzz/db";
import { BOARD_TAG } from "~/data/board";
import { processHeadshot } from "~/lib/headshot";
import { jsonError, sameOriginRejection } from "~/app/api/_lib/http";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

/** Go's own sentence for an election table that is not there yet. */
const NOT_READY = "Board photos are not ready yet.";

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

/** The signed-in member, if they hold a seat on the current board. */
async function seatHolder(
  req: NextRequest,
): Promise<{ userId: string } | { response: Response }> {
  const member = await signedIn(req);
  if ("response" in member) return member;

  let seats;
  try {
    seats = (await boardFromResults(db)) ?? [];
  } catch (error) {
    if (isUndefinedTable(error)) {
      return { response: jsonError(NOT_READY, 503) };
    }
    throw error;
  }
  if (!seats.some((seat) => seat.userId === member.userId)) {
    return {
      response: jsonError(
        "Only members on the current board can add a board photo.",
        403,
      ),
    };
  }
  return member;
}

/** The words of a session Go no longer accepts, and the one sentence it passes on. */
const GO_MESSAGES = {
  signIn: "Sign in to add a photo.",
  notReady: [NOT_READY],
};

/** Upload or replace your own photo. */
export async function POST(req: NextRequest) {
  if (servedByGo("headshot.upload")) return uploadViaGo(req);

  const holder = await seatHolder(req);
  if ("response" in holder) return holder.response;

  if (
    !(await takeToken(
      db,
      `headshot-upload:${holder.userId}`,
      HEADSHOT_UPLOAD_LIMIT,
    ))
  ) {
    return jsonError("Too many requests. Try again shortly.", 429);
  }

  const form = await req.formData();
  const file = form.get("file");
  if (!(file instanceof File)) {
    return jsonError("Choose an image to upload.", 400);
  }
  const processed = await processHeadshot(
    new Uint8Array(await file.arrayBuffer()),
  );
  if ("error" in processed) return jsonError(processed.error, 400);

  const values = {
    userId: holder.userId,
    contentType: "image/webp",
    byteSize: processed.webp.byteLength,
    bytes: processed.webp.toString("base64"),
    etag: processed.etag,
    updatedAt: new Date(),
  };
  await db
    .insert(boardPhotos)
    .values(values)
    .onConflictDoUpdate({ target: boardPhotos.userId, set: values });

  refreshBoard();
  return Response.json({ version: processed.etag });
}

/**
 * The order the route always had, with Go keeping the rows: the request is from
 * this site, then the member is signed in, then Go checks the seat and counts the
 * upload (a file sharp refuses still counts), then sharp, which is the real gate on
 * the image, then Go stores the WebP. Go's upload takes no token of its own, so
 * this route takes none either.
 */
async function uploadViaGo(req: NextRequest) {
  const member = await signedIn(req);
  if ("response" in member) return member.response;

  try {
    const { headshot } = await goBackend(req.headers.get("cookie"));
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
  if (servedByGo("headshot.removeMine")) {
    const member = await signedIn(req);
    if ("response" in member) return member.response;
    try {
      const { headshot } = await goBackend(req.headers.get("cookie"));
      await headshot.removeMine({});
    } catch (error) {
      return goFailure(error, GO_MESSAGES);
    }
    refreshBoard();
    return Response.json({ removed: true });
  }

  const holder = await seatHolder(req);
  if ("response" in holder) return holder.response;

  await db.delete(boardPhotos).where(eq(boardPhotos.userId, holder.userId));
  refreshBoard();
  return Response.json({ removed: true });
}
