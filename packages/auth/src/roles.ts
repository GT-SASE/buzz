/**
 * Portal roles. Membership is free, so `MEMBER` is simply "has signed in".
 * `ADMIN` is an officer. `SUPER_ADMIN` ranks above every officer and is the
 * only role that can change someone else's role. The Go backend decides who
 * may call what (`access` in the contract); this is what the web's own pages
 * and routes read for a courtesy gate.
 */
export type UserRole = "MEMBER" | "ADMIN" | "SUPER_ADMIN";

/** Officer tools: an admin, or a super admin who keeps every admin power. */
export function isOfficerRole(
  role: string | null | undefined,
): role is "ADMIN" | "SUPER_ADMIN" {
  return role === "ADMIN" || role === "SUPER_ADMIN";
}
