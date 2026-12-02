import type { NextRequest } from "next/server";

import { auth } from "@buzz/auth";
import { isOfficerRole } from "@buzz/auth/roles";
import { resumeDownloadHeaders } from "~/lib/resume";
import { goBackend, goFailure } from "~/rpc/upload";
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

  // Go writes the audit row before it returns the bytes, and returns nothing
  // when it cannot, so there is nothing to log here.
  try {
    const { resume } = goBackend(req.headers.get("cookie"));
    const file = await resume.downloadMember({ memberId: id });
    return new Response(new Uint8Array(file.data), {
      headers: resumeDownloadHeaders(file.fileName),
    });
  } catch (error) {
    return goFailure(error, { signIn: "Sign in required." });
  }
}
