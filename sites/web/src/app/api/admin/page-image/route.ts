import type { NextRequest } from "next/server";

import {
  goBackend,
  goFailure,
  isUndefinedTable,
  PAGE_IMAGE_UPLOAD_LIMIT,
  pageImageUrl,
  recordAudit,
  servedByGo,
  takeToken,
} from "@buzz/api";
import { auth } from "@buzz/auth";
import { db, isOfficerRole, pageImages } from "@buzz/db";
import { processPageImage } from "~/lib/page-image";
import { jsonError, sameOriginRejection } from "~/app/api/_lib/http";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

/** The route's own sentence for a limit, and Go's for a table that is not there yet. */
const LIMIT = "Too many uploads. Try again shortly.";
const NOT_READY = "Image uploads are not ready yet.";

/** An officer uploads an image for a page; the reply is the URL to put in Markdown. */
export async function POST(req: NextRequest) {
  const rejected = sameOriginRejection(req);
  if (rejected) return rejected;

  const session = await auth();
  if (!session?.user) return jsonError("Sign in to upload an image.", 401);
  if (!isOfficerRole(session.user.role)) {
    return jsonError("Only officers can upload page images.", 403);
  }
  const actorId = session.user.id;

  if (servedByGo("page.uploadImage")) return uploadViaGo(req);

  if (
    !(await takeToken(db, `page-image:${actorId}`, PAGE_IMAGE_UPLOAD_LIMIT))
  ) {
    return jsonError(LIMIT, 429);
  }

  const form = await req.formData();
  const file = form.get("file");
  if (!(file instanceof File)) {
    return jsonError("Choose an image to upload.", 400);
  }
  const processed = await processPageImage(
    new Uint8Array(await file.arrayBuffer()),
  );
  if ("error" in processed) return jsonError(processed.error, 400);
  if (processed.height > 10_000) {
    return jsonError("That image is too tall. Crop it and try again.", 400);
  }

  try {
    const id = crypto.randomUUID();
    await db.transaction(async (tx) => {
      await tx.insert(pageImages).values({
        id,
        contentType: "image/webp",
        byteSize: processed.webp.byteLength,
        width: processed.width,
        height: processed.height,
        bytes: processed.webp.toString("base64"),
        etag: processed.etag,
        createdById: actorId,
      });
      await recordAudit(tx, {
        actorId,
        action: "page.upload_image",
        targetType: "page",
        targetId: id,
        targetLabel: file.name.slice(0, 120),
        after: {
          width: processed.width,
          height: processed.height,
          bytes: processed.webp.byteLength,
        },
      });
    });
    return Response.json({
      id,
      url: pageImageUrl(id),
      width: processed.width,
      height: processed.height,
    });
  } catch (error) {
    if (isUndefinedTable(error)) {
      return jsonError(NOT_READY, 503);
    }
    throw error;
  }
}

/**
 * The order the route always had, with Go keeping the rows: the request is from
 * this site, the caller is an officer (both already checked), then Go counts the
 * upload (a file sharp refuses still counts), then sharp, which is the real gate on
 * the image, then Go stores the WebP and the audit row together. Go's upload takes
 * no token of its own, so this route takes none either.
 */
async function uploadViaGo(req: NextRequest) {
  try {
    const { page } = await goBackend(req.headers.get("cookie"));
    await page.reserveImageUpload({});

    // A body that is not a form, or is cut short, is a request with no file.
    const form = await req.formData().catch(() => null);
    const file = form?.get("file");
    if (!(file instanceof File)) {
      return jsonError("Choose an image to upload.", 400);
    }
    const processed = await processPageImage(
      new Uint8Array(await file.arrayBuffer()),
    );
    if ("error" in processed) return jsonError(processed.error, 400);
    if (processed.height > 10_000) {
      return jsonError("That image is too tall. Crop it and try again.", 400);
    }

    const stored = await page.uploadImage({
      fileName: file.name,
      data: processed.webp,
      width: processed.width,
      height: processed.height,
    });
    return Response.json({
      id: stored.id,
      url: pageImageUrl(stored.id),
      width: processed.width,
      height: processed.height,
    });
  } catch (error) {
    return goFailure(error, {
      signIn: "Sign in to upload an image.",
      limit: LIMIT,
      notReady: [NOT_READY],
    });
  }
}
