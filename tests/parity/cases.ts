import { AUDIT_CASES } from "./cases/audit";
import { CHAPTER_CASES } from "./cases/chapter";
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

export const CASES: Case[] = [
  whoamiAs("member", "a member"),
  whoamiAs("officer", "an officer"),
  whoamiAs("superAdmin", "a super admin"),
  whoamiAs("nameless", "a member with no name"),
  whoamiAs("anonymous", "no session cookie is refused"),
  whoamiAs("unknown", "an unknown session token is refused"),
  whoamiAs("expired", "an expired session is refused"),
  ...AUDIT_CASES,
  ...CHAPTER_CASES,
];
