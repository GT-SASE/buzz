import type { SQL } from "bun";

import { CASES as announcementHeadshot } from "./announcement-headshot";
import type { Case, TsCall, Who } from "./harness";

/**
 * The parity cases: one or more per procedure in `GO` or `SHADOW`
 * (`tests/api/backend-routing.test.ts` fails when one has none). A case names
 * who calls and what TypeScript answers; the harness asks Go the same thing and
 * compares answers and table rows.
 */

/**
 * TypeScript's `auth.whoami`. It has no procedure, so this is what one would
 * be: the signed-in user as `auth()` makes it, behind the real
 * `protectedProcedure`, with an unset name as `null` like the Go conversion.
 */
async function whoami({ session }: TsCall) {
  const { createCallerFactory, createTRPCRouter, protectedProcedure } =
    await import("../../packages/api/src/trpc");
  const router = createTRPCRouter({
    auth: createTRPCRouter({
      whoami: protectedProcedure.query(({ ctx }) => {
        const { id, email, name, role } = ctx.session.user;
        return { id, email, name: name ?? null, role };
      }),
    }),
  });
  return createCallerFactory(router)({
    session,
    headers: new Headers(),
    db: undefined,
  } as never).auth.whoami();
}

const whoamiAs = (who: Who, name: string): Case => ({
  name: `auth.whoami: ${name}`,
  path: "auth.whoami",
  as: who,
  readOnly: true,
  ts: whoami,
});

// The fixed callers are users "parity-<who>" (see harness.ts).
const MEMBER = "parity-member";

const savedPreferences = (sql: SQL) =>
  sql`insert into public.buzz_notification_preference ("userId", "eventEmails", "electionEmails") values (${MEMBER}, false, true)`;

const savedResume = (sql: SQL) =>
  sql`insert into public.buzz_resume ("userId", "fileName", "mimeType", "byteSize", "fileBytes", "uploadedAt")
      values (${MEMBER}, 'resume.pdf', 'application/pdf', 13, ${Buffer.from("%PDF-1.4 test").toString("base64")}, '2026-09-06T12:00:00Z')`;

/** One case of a procedure the router answers itself, on the default `ts`. */
const call = (path: string, name: string, rest: Partial<Case> = {}): Case => ({
  name: `${path}: ${name}`,
  path,
  as: "member",
  ...rest,
});

export const CASES: Case[] = [
  whoamiAs("member", "a member"),
  whoamiAs("officer", "an officer"),
  whoamiAs("superAdmin", "a super admin"),
  whoamiAs("nameless", "a member with no name"),
  whoamiAs("anonymous", "no session cookie is refused"),
  whoamiAs("unknown", "an unknown session token is refused"),
  whoamiAs("expired", "an expired session is refused"),

  // P7. `resume.upload`, `resume.download` and `resume.downloadMember` are the
  // route handlers' calls and have no tRPC procedure to run on the TypeScript
  // side; their cases come with the routes' move behind the facade.
  call("notification.mine", "a member who never saved a choice", {
    readOnly: true,
  }),
  call("notification.mine", "a saved choice", {
    readOnly: true,
    seed: savedPreferences,
  }),
  call("notification.mine", "no session cookie is refused", {
    as: "anonymous",
    readOnly: true,
  }),
  call("notification.save", "a first save", {
    input: { eventEmails: false, electionEmails: true },
  }),
  call("notification.save", "replaces a saved choice", {
    input: { eventEmails: true, electionEmails: false },
    seed: savedPreferences,
  }),
  call("notification.save", "a missing switch is refused", {
    input: { eventEmails: true },
  }),
  call("notification.save", "no session cookie is refused", {
    as: "anonymous",
    input: { eventEmails: true, electionEmails: true },
  }),
  call("resume.mine", "a member with no resume", { readOnly: true }),
  call("resume.mine", "a member with a resume", {
    readOnly: true,
    seed: savedResume,
  }),
  call("resume.mine", "no session cookie is refused", {
    as: "anonymous",
    readOnly: true,
  }),
  call("resume.remove", "deletes the member's resume", { seed: savedResume }),
  call("resume.remove", "a member with no resume is not found"),
  call("resume.remove", "no session cookie is refused", { as: "anonymous" }),
  ...announcementHeadshot,
];
