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
  "notification.mine",
  "notification.save",
  "resume.mine",
  // resume.remove and headshot.remove wait for the upload routes. Those routes
  // (resume, headshot, the officer's resume download) still use the database and
  // their own tokens directly, and move to Go with their own flip; the two follow
  // it. See "Board photos" and "Stored bytes" in docs/go-backend.md.
  "announcement.get",
  "announcement.set",
  "headshot.mine",
  "headshot.seats",
];
// `chapter.*` is not here on purpose: its answers carry the instant they were
// asked at (the past and upcoming split, the 30-day window, `until`), and Go
// answers after TypeScript, so a shadow call would differ by design. Its parity
// cases fix both clocks instead. Leave out any query that reads the clock.
export const SHADOW: readonly string[] = [
  "committee.byId",
  "committee.cycles",
  "committee.list",
  "committee.mine",
  "member.byId",
  "member.graduationYears",
  "member.leaderboard",
  "member.leaderboardPreference",
  "member.list",
  // Not member.metrics: its `since` instants are the clock, so Go, which answers
  // after TypeScript, would differ on every call. Its parity case reads it.
  "member.profile",
  "page.byId",
  "page.list",
  "page.versions",
  "mentorship.mine",
  "mentorship.groups",
  "mentorship.myGroup",
  "election.years",
  "mentorship.list",
  "mentorship.semesters",
  "event.getById",
  "event.home",
  "event.listAll",
  "event.myEvents",
  "event.myRsvps",
  "event.myStats",
  "event.rsvpState",
  "event.upcoming",
  "audit.actors",
  "audit.log",
  "audit.ledger",
];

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
