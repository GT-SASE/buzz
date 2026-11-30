import { eq } from "drizzle-orm";
import type { NextRequest } from "next/server";

import {
  decodeResumeBytes,
  goBackend,
  goFailure,
  isUndefinedTable,
  recordAudit,
  resumeDownloadHeaders,
  servedByGo,
} from "@buzz/api";
import { auth } from "@buzz/auth";
import { db, isOfficerRole, resumes, users } from "@buzz/db";
import { jsonError, sameOriginRejection } from "~/app/api/_lib/http";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

export async function GET(
  req: NextRequest,
  { params }: { params: Promise<{ id: string }> },
) {
  // This read writes an audit row, so a link from another site must not make one.
  const rejected = sameOriginRejection(req);
  if (rejected) return rejected;

  const session = await auth();
  if (!session?.user) {
    return jsonError("Sign in required.", 401);
  }
  if (!isOfficerRole(session.user.role)) {
    return jsonError("Officer access required.", 403);
  }

  const { id } = await params;
  if (!id) {
    return jsonError("Resume not found.", 404);
  }

  if (servedByGo("resume.downloadMember")) {
    // Go writes the audit row before it returns the bytes, and returns nothing
    // when it cannot, so there is nothing to log here.
    try {
      const { resume } = await goBackend(req.headers.get("cookie"));
      const file = await resume.downloadMember({ memberId: id });
      return new Response(new Uint8Array(file.data), {
        headers: resumeDownloadHeaders(file.fileName),
      });
    } catch (error) {
      return goFailure(error, { signIn: "Sign in required." });
    }
  }

  let row;
  try {
    [row] = await db
      .select({
        userId: resumes.userId,
        fileName: resumes.fileName,
        byteSize: resumes.byteSize,
        fileBytes: resumes.fileBytes,
        email: users.email,
      })
      .from(resumes)
      .innerJoin(users, eq(users.id, resumes.userId))
      .where(eq(resumes.userId, id));
  } catch (error) {
    if (isUndefinedTable(error)) {
      return jsonError("Resume not found.", 404);
    }
    throw error;
  }

  if (!row) {
    return jsonError("Resume not found.", 404);
  }

  // Before the bytes leave: a download that cannot be logged is not served.
  await recordAudit(db, {
    actorId: session.user.id,
    action: "resume.download",
    targetType: "member",
    targetId: row.userId,
    targetLabel: row.email,
    after: { fileName: row.fileName, bytes: row.byteSize },
  });

  return new Response(decodeResumeBytes(row.fileBytes), {
    headers: resumeDownloadHeaders(row.fileName),
  });
}
