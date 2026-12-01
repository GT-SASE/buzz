/**
 * Which procedures the Go backend answers. The two lists are code on purpose:
 * a flip is a one-line PR, reviewed and reverted like any other change.
 *
 * - `GO`: Go serves the call and TypeScript never runs it.
 * - `SHADOW`: TypeScript serves it; after the response goes out, Go is asked
 *   the same thing and any difference lands in `buzz_parity_diff`.
 *
 * Entries are a procedure path (`event.getById`), a router (`event.*`) or `*`.
 * A router's queries join `SHADOW` when its Go service and parity cases land,
 * and a mutation stays off until its flip; `GO` holds what has flipped.
 *
 * `BUZZ_FORCE_TS` is the rollback: the same kind of list, comma separated,
 * that sends matching procedures back to TypeScript. It needs a redeploy.
 */
export const GO: readonly string[] = [
  "announcement.*",
  "audit.*",
  "chapter.*",
  "committee.*",
  "election.*",
  "event.*",
  "headshot.*",
  "member.*",
  "mentorship.*",
  "notification.*",
  "page.*",
  // One entry per router, never `*`, so a new router is a deliberate edit here:
  // until it is listed the browser proxy refuses it. `headshot.*`, `page.*` and
  // `resume.*` also cover what the upload routes ask of Go (`ROUTE_CALLS`):
  // resume.upload, resume.download, resume.downloadMember, headshot.upload,
  // headshot.removeMine and page.uploadImage.
  "resume.*",
];
// Nothing is shadowed: every router has flipped. The rule stays for a router
// the next change adds.
export const SHADOW: readonly string[] = [];

/**
 * Queries that write something, so a second implementation answering them
 * would write it twice: rate-limit tokens, audit rows, and the lazy election
 * flips. They are never shadowed, whatever `SHADOW` says. A test keeps this
 * list complete (`tests/api/backend-routing.test.ts`).
 */
export const NEVER_SHADOW: readonly string[] = [
  "committee.exportCycle",
  "election.current",
  "election.exportTally",
  "election.list",
  "event.exportAttendance",
  "event.peek",
  "member.exportRoster",
];

/**
 * What the upload routes ask of Go. They are route handlers, not tRPC
 * procedures, so no procedure has these names; `GO` may still list them, or
 * their router (`resume.*`), and a route serves from Go exactly when
 * `routeFor` says so for its path. `BUZZ_FORCE_TS` is their rollback too.
 * `level` is what the route checks before it calls, and what Go requires.
 */
export const ROUTE_CALLS = {
  "resume.download": { type: "query", level: "member" },
  "resume.downloadMember": { type: "query", level: "officer" },
  "resume.upload": { type: "mutation", level: "member" },
  "headshot.upload": { type: "mutation", level: "member" },
  "headshot.removeMine": { type: "mutation", level: "member" },
  "page.uploadImage": { type: "mutation", level: "officer" },
} as const;

export type RouteCall = keyof typeof ROUTE_CALLS;

export type Route = "ts" | "go" | "shadow";

export type Lists = {
  go: readonly string[];
  shadow: readonly string[];
  forceTs: readonly string[];
};

/** The lists in force: the two in git, and `BUZZ_FORCE_TS` read now. */
export function currentLists(): Lists {
  const forceTs = (process.env.BUZZ_FORCE_TS ?? "")
    .split(",")
    .map((pattern) => pattern.trim())
    .filter(Boolean);
  return { go: GO, shadow: SHADOW, forceTs };
}

export function matches(pattern: string, path: string): boolean {
  if (pattern === "*" || pattern === path) return true;
  return pattern.endsWith(".*") && path.startsWith(pattern.slice(0, -1));
}

const listed = (patterns: readonly string[], path: string) =>
  patterns.some((pattern) => matches(pattern, path));

/**
 * Who serves a call. Only a query is ever shadowed, and never one in
 * `NEVER_SHADOW`; a mutation in `SHADOW` is ignored here and fails the rule
 * test. A path in both lists goes to Go.
 */
export function routeFor(
  path: string,
  type: string,
  lists: Lists = currentLists(),
): Route {
  if (listed(lists.forceTs, path)) return "ts";
  if (listed(lists.go, path)) return "go";
  if (
    type === "query" &&
    listed(lists.shadow, path) &&
    !NEVER_SHADOW.includes(path)
  ) {
    return "shadow";
  }
  return "ts";
}
