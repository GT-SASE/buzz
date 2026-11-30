/**
 * Calls the Go backend in place of a tRPC procedure (`GO`), or after one
 * (`SHADOW`). Nothing here runs unless `routing.ts` names the procedure, and
 * `trpc.ts` loads this file only then.
 */
import { TRPCError } from "@trpc/server";
import { sql } from "drizzle-orm";

import { createBackendClient } from "@buzz/contract";
import { AuditService } from "@buzz/contract/gen/buzz/v1/audit_pb";
import { AuthService } from "@buzz/contract/gen/buzz/v1/auth_pb";
import { ChapterService } from "@buzz/contract/gen/buzz/v1/chapter_pb";
import { AnnouncementService } from "@buzz/contract/gen/buzz/v1/announcement_pb";
import { CommitteeService } from "@buzz/contract/gen/buzz/v1/committee_pb";
import { ElectionService } from "@buzz/contract/gen/buzz/v1/election_pb";
import { EventService } from "@buzz/contract/gen/buzz/v1/event_pb";
import { MentorshipService } from "@buzz/contract/gen/buzz/v1/mentorship_pb";
import { NotificationService } from "@buzz/contract/gen/buzz/v1/notification_pb";
import { PageService } from "@buzz/contract/gen/buzz/v1/page_pb";
import { ResumeService } from "@buzz/contract/gen/buzz/v1/resume_pb";
import { HeadshotService } from "@buzz/contract/gen/buzz/v1/headshot_pb";
import { parityDiffs, type db } from "@buzz/db";
import type { DescService } from "@bufbuild/protobuf";
import type { Defer } from "../trpc";
import { compare, outcomeOf, type Diff, type Outcome } from "./diff";
import { fromLegacy, toLegacyResponse, toTRPCError } from "./legacy";

/**
 * The Go service behind each tRPC router. A router's PR adds its line.
 * `auth` is not a tRPC router: `auth.whoami` is the one method that has no
 * procedure, kept for the parity harness.
 */
export const SERVICES: Record<string, DescService> = {
  auth: AuthService,
  committee: CommitteeService,
  election: ElectionService,
  notification: NotificationService,
  page: PageService,
  resume: ResumeService,
  announcement: AnnouncementService,
  headshot: HeadshotService,
  mentorship: MentorshipService,
  event: EventService,
  audit: AuditService,
  chapter: ChapterService,
};

/** Where the service is and the secret that proves a call is ours. */
export type Target = { baseUrl: string; internalSecret: string };

const GO_TIMEOUT_MS = 15_000;
const SHADOW_TIMEOUT_MS = 5_000;

function isHttp(raw: string): boolean {
  try {
    return /^https?:$/.test(new URL(raw).protocol);
  } catch {
    return false;
  }
}

function targetFromEnv(): Target {
  const baseUrl = process.env.PRIVATE_API_URL;
  const internalSecret = process.env.BACKEND_INTERNAL_SECRET;
  // The secret and the session travel to this address, so it must be one fetch
  // will reach as http or https and nothing else.
  if (!baseUrl || !internalSecret || !isHttp(baseUrl)) {
    throw new TRPCError({
      code: "SERVICE_UNAVAILABLE",
      message: "Backend is not configured.",
    });
  }
  return { baseUrl, internalSecret };
}

type Client = Record<
  string,
  (request: unknown, options: { timeoutMs: number }) => Promise<never>
>;

export type CallOptions = {
  /** The caller's `Cookie` header. */
  cookie: string | null;
  /** A call made only to compare: Go serves it from a read-only pool. */
  shadow?: boolean;
  target?: Target;
};

/**
 * What `path` (`event.getById`) answers when Go serves it, in the shape the
 * procedure returns. Every failure is a `TRPCError`.
 */
export async function callGo(
  path: string,
  input: unknown,
  { cookie, shadow = false, target }: CallOptions,
): Promise<unknown> {
  const [router = "", procedure = ""] = path.split(".");
  const service = SERVICES[router];
  const method = service?.method[procedure];
  if (!service || !method) throw new Error(`No Go method for ${path}.`);
  try {
    const { baseUrl, internalSecret } = target ?? targetFromEnv();
    const client = createBackendClient(service, {
      baseUrl,
      internalSecret,
      cookie,
      shadow,
    }) as unknown as Client;
    const response = await client[method.localName]!(
      fromLegacy(method.input, input),
      { timeoutMs: shadow ? SHADOW_TIMEOUT_MS : GO_TIMEOUT_MS },
    );
    return toLegacyResponse(method.output, response);
  } catch (cause) {
    throw toTRPCError(cause);
  }
}

/** Records a difference, or counts it once more. Never a value: see `diff.ts`. */
export async function record(
  database: typeof db,
  path: string,
  diff: Diff,
  userId: string | undefined,
): Promise<void> {
  await database
    .insert(parityDiffs)
    .values({ path, ...diff, userId })
    .onConflictDoUpdate({
      target: [parityDiffs.path, parityDiffs.kind, parityDiffs.fields],
      set: {
        count: sql`${parityDiffs.count} + 1`,
        lastSeenAt: sql`now()`,
        userId,
      },
    });
}

// At most this many comparisons a minute for each procedure on each instance.
// Shadow is a sample, not a mirror: it must never add load worth noticing.
const SHADOW_PER_MINUTE = 60;
const MINUTE_MS = 60_000;
const windows = new Map<string, { start: number; count: number }>();

function admitted(path: string, now: number): boolean {
  const window = windows.get(path);
  if (!window || now - window.start >= MINUTE_MS) {
    windows.set(path, { start: now, count: 1 });
    return true;
  }
  return ++window.count <= SHADOW_PER_MINUTE;
}

// A Go that could not be reached says nothing about whether it agrees, and
// writing a row for each such call would add a write to every request while it
// is down. They are counted here and logged at most once a minute instead.
const UNREACHED = new Set([
  "SERVICE_UNAVAILABLE",
  "TIMEOUT",
  "CLIENT_CLOSED_REQUEST",
]);
const unreached = { count: 0, loggedAt: 0 };

function noteUnreached(path: string, code: string, now: number) {
  unreached.count++;
  if (now - unreached.loggedAt < MINUTE_MS) return;
  console.warn(
    JSON.stringify({
      level: "warn",
      event: "parity.unreached",
      path,
      code,
      count: unreached.count,
    }),
  );
  unreached.count = 0;
  unreached.loggedAt = now;
}

type ShadowContext = {
  db: typeof db;
  headers: Headers;
  session: { user?: { id?: string } | null } | null;
  defer?: Defer;
};

/**
 * Asks Go what TypeScript just answered (`ts`) and records any difference.
 * Only a signed-in call is compared, and only a sample of them (see
 * `SHADOW_PER_MINUTE`). The question goes out through `ctx.defer` (Next's
 * `after`), so it never delays or changes the response; where there is no
 * `defer` (tests, scripts) it runs in place. Nothing here throws.
 */
export async function shadow(
  ctx: ShadowContext,
  path: string,
  getRawInput: () => Promise<unknown>,
  ts: Outcome,
): Promise<void> {
  const userId = ctx.session?.user?.id;
  if (!userId || !admitted(path, Date.now())) return;
  const run = async () => {
    try {
      const go = await outcomeOf(async () =>
        callGo(path, await getRawInput(), {
          cookie: ctx.headers.get("cookie"),
          shadow: true,
        }),
      );
      if (!go.ok && UNREACHED.has(go.error.code)) {
        noteUnreached(path, go.error.code, Date.now());
        return;
      }
      const diff = compare(ts, go);
      if (diff) await record(ctx.db, path, diff, userId);
    } catch (error) {
      console.error(
        JSON.stringify({
          level: "error",
          event: "parity.error",
          path,
          message: error instanceof Error ? error.message : String(error),
        }),
      );
    }
  };
  if (ctx.defer) ctx.defer(run);
  else await run();
}
