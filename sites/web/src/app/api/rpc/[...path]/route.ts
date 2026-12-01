import { after, type NextRequest } from "next/server";

import { sameOriginRejection } from "~/app/api/_lib/http";
import { backendTarget, drainAnnouncements } from "~/rpc/backend";
import { proxyRpc } from "~/rpc/proxy";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

// A call that leaves an election announcement owed is followed by a drain in
// after(), which sends inside this function's time: Go gets up to 55 s for it.
export const maxDuration = 60;

/**
 * The browser's way to Go: `POST /api/rpc/buzz.v1.<Service>/<Method>`, Connect
 * over JSON. Go checks the session and the method's access for itself; this
 * route checks where the call comes from and what it asks for (`proxyRpc`).
 * POST only: a read is a POST too, so every call passes the same-origin check.
 */
export async function POST(
  req: NextRequest,
  { params }: { params: Promise<{ path: string[] }> },
) {
  const rejected = sameOriginRejection(req);
  if (rejected) return rejected;

  const { path } = await params;
  return proxyRpc(req, path, {
    target: backendTarget(),
    onDrain: () => after(() => drainAnnouncements()),
  });
}
