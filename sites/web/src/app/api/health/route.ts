import { pool } from "@buzz/auth/db";
import { logLoadError } from "~/lib/log-error";

export const dynamic = "force-dynamic";
export const runtime = "nodejs";

const build = {
  version: process.env.NEXT_PUBLIC_APP_VERSION,
  commit: process.env.NEXT_PUBLIC_APP_COMMIT,
};

export async function GET() {
  const startedAt = Date.now();

  try {
    await pool.query("select id from buzz_user limit 1");
  } catch (error) {
    logLoadError("health.database", error);

    return Response.json(
      { status: "degraded", database: "unreachable", ...build },
      { status: 503, headers: { "Cache-Control": "no-store" } },
    );
  }

  return Response.json(
    {
      status: "ok",
      database: "ok",
      latencyMs: Date.now() - startedAt,
      ...build,
    },
    { status: 200, headers: { "Cache-Control": "no-store" } },
  );
}
