import { Code, ConnectError } from "@connectrpc/connect";
import type { NextRequest } from "next/server";

import { auth } from "@buzz/auth";
import { RESUME_MAX_BYTES, resumeDownloadHeaders } from "~/lib/resume";
import { goBackend, goFailure, isoOf } from "~/rpc/upload";
import { jsonError, sameOriginRejection } from "~/app/api/_lib/http";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

/** The same words as Go, for a file over the limit. */
const TOO_LARGE = "Resumes must be a PDF of 2 MB or less.";

/** What a multipart form adds to the file it carries, with room to spare. */
const FORM_SLACK_BYTES = 64 * 1024;

/** Go's own sentence for a table that is not there yet: the only one passed on. */
const NOT_READY = "Resume storage is not ready yet.";

export async function GET(req: NextRequest) {
  const session = await auth();
  if (!session?.user) {
    return jsonError("Sign in to download your resume.", 401);
  }

  try {
    const { resume } = goBackend(req.headers.get("cookie"));
    const file = await resume.download({});
    return new Response(new Uint8Array(file.data), {
      headers: resumeDownloadHeaders(file.fileName),
    });
  } catch (error) {
    return goFailure(error, { signIn: "Sign in to download your resume." });
  }
}

/**
 * Go keeps the rules of the file and takes the limiter token itself, before it
 * looks at the file. What Go never sees is what Next refuses first, and each of
 * those must cost what it always cost, or a member could loop them without
 * ever being limited:
 *
 * - a request whose `Content-Length` is well over the limit is refused before the
 *   body is read, at no cost, as the body is never read;
 * - no file, and a file over the limit, spend the token Go would have taken
 *   (`refusedAfterToken`). A file over the limit is refused here and not sent
 *   because Connect JSON grows bytes by a third, so one of about 3.75 MB would
 *   meet Go's 5 MB read limit and a different message.
 */
export async function POST(req: NextRequest) {
  const rejected = sameOriginRejection(req);
  if (rejected) return rejected;

  const session = await auth();
  if (!session?.user) {
    return jsonError("Sign in to upload a resume.", 401);
  }

  const length = Number(req.headers.get("content-length"));
  if (Number.isFinite(length) && length > RESUME_MAX_BYTES + FORM_SLACK_BYTES) {
    return jsonError(TOO_LARGE, 413);
  }

  const cookie = req.headers.get("cookie");
  // A body that is not a form, or is cut short, is a request with no file: it counts.
  const form = await req.formData().catch(() => null);
  const file = form?.get("file");
  if (!(file instanceof File)) {
    return refusedAfterToken(cookie, "Choose a PDF to upload.");
  }
  if (file.size > RESUME_MAX_BYTES) {
    return refusedAfterToken(cookie, TOO_LARGE);
  }
  try {
    const { resume } = goBackend(cookie);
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

/**
 * A refusal Go does not make, for a member who has not used up their uploads.
 * Go's upload takes the member's token before it reads the file and then
 * refuses an empty one, so an empty upload spends the hit these refusals have
 * always cost and stores nothing. Over the limit it is a 429, as before.
 */
async function refusedAfterToken(cookie: string | null, message: string) {
  try {
    const { resume } = goBackend(cookie);
    await resume.upload({
      fileName: "",
      contentType: "",
      data: new Uint8Array(),
    });
  } catch (error) {
    if (error instanceof ConnectError && error.code === Code.InvalidArgument) {
      return jsonError(message, 400);
    }
    return goFailure(error, { signIn: "Sign in to upload a resume." });
  }
  return jsonError(message, 400);
}
