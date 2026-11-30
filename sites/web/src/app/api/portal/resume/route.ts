import { eq } from "drizzle-orm";
import type { NextRequest } from "next/server";

import {
  decodeResumeBytes,
  goBackend,
  goFailure,
  isoOf,
  parseResumeUpload,
  resumeDownloadHeaders,
  RESUME_MAX_BYTES,
  RESUME_UPLOAD_LIMIT,
  servedByGo,
  takeToken,
  isUndefinedTable,
} from "@buzz/api";
import { auth } from "@buzz/auth";
import { db, resumes } from "@buzz/db";
import { jsonError, sameOriginRejection } from "~/app/api/_lib/http";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

/** The same words as the TypeScript parse below and as Go, for a file over the limit. */
const TOO_LARGE = "Resumes must be a PDF of 2 MB or less.";

/** What a multipart form adds to the file it carries, with room to spare. */
const FORM_SLACK_BYTES = 64 * 1024;

/** The limiter key of a member's uploads: the one Go counts under, and this route did. */
const uploadKey = (userId: string) => `resume-upload:${userId}`;

/** Go's own sentence for a table that is not there yet: the only one passed on. */
const NOT_READY = "Resume storage is not ready yet.";

export async function GET(req: NextRequest) {
  const session = await auth();
  if (!session?.user) {
    return jsonError("Sign in to download your resume.", 401);
  }

  if (servedByGo("resume.download")) {
    try {
      const { resume } = await goBackend(req.headers.get("cookie"));
      const file = await resume.download({});
      return new Response(new Uint8Array(file.data), {
        headers: resumeDownloadHeaders(file.fileName),
      });
    } catch (error) {
      return goFailure(error, {
        signIn: "Sign in to download your resume.",
      });
    }
  }

  let row;
  try {
    row = await db.query.resumes.findFirst({
      where: eq(resumes.userId, session.user.id),
    });
  } catch (error) {
    if (isUndefinedTable(error)) {
      return jsonError("Resume not found.", 404);
    }
    throw error;
  }

  if (!row) {
    return jsonError("Resume not found.", 404);
  }

  return new Response(decodeResumeBytes(row.fileBytes), {
    headers: resumeDownloadHeaders(row.fileName),
  });
}

export async function POST(req: NextRequest) {
  const rejected = sameOriginRejection(req);
  if (rejected) return rejected;

  const session = await auth();
  if (!session?.user) {
    return jsonError("Sign in to upload a resume.", 401);
  }

  if (servedByGo("resume.upload")) return uploadViaGo(req, session.user.id);

  if (!(await takeToken(db, uploadKey(session.user.id), RESUME_UPLOAD_LIMIT))) {
    return jsonError("Too many requests. Try again shortly.", 429);
  }

  const form = await req.formData();
  const file = form.get("file");
  if (!(file instanceof File)) {
    return jsonError("Choose a PDF to upload.", 400);
  }

  const parsed = parseResumeUpload({
    name: file.name,
    type: file.type,
    bytes: new Uint8Array(await file.arrayBuffer()),
  });
  if ("error" in parsed) {
    return jsonError(parsed.error, 400);
  }

  const now = new Date();
  try {
    await db
      .insert(resumes)
      .values({
        userId: session.user.id,
        fileName: parsed.fileName,
        mimeType: parsed.mimeType,
        byteSize: parsed.byteSize,
        fileBytes: parsed.fileBytes,
        uploadedAt: now,
      })
      .onConflictDoUpdate({
        target: resumes.userId,
        set: {
          fileName: parsed.fileName,
          mimeType: parsed.mimeType,
          byteSize: parsed.byteSize,
          fileBytes: parsed.fileBytes,
          uploadedAt: now,
        },
      });
  } catch (error) {
    if (isUndefinedTable(error)) {
      return jsonError("Resume storage is not ready yet.", 503);
    }
    throw error;
  }

  return Response.json({
    fileName: parsed.fileName,
    byteSize: parsed.byteSize,
    uploadedAt: now.toISOString(),
  });
}

/**
 * Go keeps the rules of the file and takes the limiter token itself, before it
 * looks at the file, as this route did. What Go never sees is what Next refuses
 * first, and each of those must cost what it cost, or a member could loop them
 * without ever being limited:
 *
 * - a request whose `Content-Length` is well over the limit is refused before the
 *   body is read, at no cost, as the body is never read;
 * - no file, and a file over the limit, take the token Go would have taken, under
 *   the same key. A file over the limit is refused here and not sent because
 *   Connect JSON grows bytes by a third, so one of about 3.75 MB would meet Go's
 *   5 MB read limit and a different message.
 */
async function uploadViaGo(req: NextRequest, actorId: string) {
  const length = Number(req.headers.get("content-length"));
  if (Number.isFinite(length) && length > RESUME_MAX_BYTES + FORM_SLACK_BYTES) {
    return jsonError(TOO_LARGE, 413);
  }

  // A body that is not a form, or is cut short, is a request with no file: it counts.
  const form = await req.formData().catch(() => null);
  const file = form?.get("file");
  if (!(file instanceof File)) {
    return refusedAfterToken(actorId, "Choose a PDF to upload.");
  }
  if (file.size > RESUME_MAX_BYTES) {
    return refusedAfterToken(actorId, TOO_LARGE);
  }
  try {
    const { resume } = await goBackend(req.headers.get("cookie"));
    const saved = await resume.upload({
      fileName: file.name,
      contentType: file.type,
      data: new Uint8Array(await file.arrayBuffer()),
    });
    return Response.json({
      fileName: saved.fileName,
      byteSize: saved.byteSize,
      uploadedAt: isoOf(saved.uploadedAt),
    });
  } catch (error) {
    return goFailure(error, {
      signIn: "Sign in to upload a resume.",
      notReady: [NOT_READY],
    });
  }
}

/** A refusal Go does not make, for a member who has not used up their uploads. */
async function refusedAfterToken(actorId: string, message: string) {
  if (!(await takeToken(db, uploadKey(actorId), RESUME_UPLOAD_LIMIT))) {
    return jsonError("Too many requests. Try again shortly.", 429);
  }
  return jsonError(message, 400);
}
