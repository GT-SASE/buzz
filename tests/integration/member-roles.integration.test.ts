import { afterAll, beforeAll, describe, expect, it, mock } from "bun:test";

import type { AuditAction } from "../../packages/db/src/schema";
import { stubEnv } from "../helpers/env";

mock.module("../../packages/auth/src/index.ts", () => ({
  auth: async () => null,
  handlers: {},
  signIn: async () => undefined,
  signOut: async () => undefined,
}));

const { auditLog, db, sessions, users } =
  await import("../../packages/db/src/index");
const { createCaller } = await import("../../packages/api/src/root");
// These procedures are in GO, so a call goes to Go unless it is forced back. This
// tests the TypeScript router, which is what the parity harness compares Go against.
stubEnv("BUZZ_FORCE_TS", "*");
const { and, eq, inArray } =
  await import("../../packages/db/node_modules/drizzle-orm/index.js");

const SLOW = 60_000;

type Role = "MEMBER" | "ADMIN" | "SUPER_ADMIN";
type TestUser = { id: string; email: string };

/** A caller whose session says `role`, whatever the row says by now. */
function callerFor(user: TestUser, role: Role) {
  return createCaller({
    db,
    session: {
      user: { id: user.id, role, email: user.email, name: user.id },
      expires: new Date(Date.now() + 86_400_000).toISOString(),
    },
    headers: new Headers(),
  });
}

describe.skipIf(!process.env.DATABASE_URL)("member roles and sessions", () => {
  const suffix = crypto.randomUUID().slice(0, 8);
  const userIds: string[] = [];

  async function makeUser(label: string, role: Role): Promise<TestUser> {
    const id = `mr-${label}-${suffix}`;
    const email = `${id}@vitest.local`;
    await db.insert(users).values({ id, email, role, name: label });
    userIds.push(id);
    return { id, email };
  }

  const auditFor = (action: AuditAction, targetId: string) =>
    db
      .select()
      .from(auditLog)
      .where(and(eq(auditLog.action, action), eq(auditLog.targetId, targetId)));

  afterAll(async () => {
    await db.delete(auditLog).where(inArray(auditLog.targetId, userIds));
    await db.delete(users).where(inArray(users.id, userIds));
  }, SLOW);

  describe("member.setRole", () => {
    let first: TestUser;
    let second: TestUser;

    beforeAll(async () => {
      first = await makeUser("super-a", "SUPER_ADMIN");
      second = await makeUser("super-b", "SUPER_ADMIN");
    }, SLOW);

    // Each call passed the super admin check on a session read before the
    // other's write. Without the caller's lock both commit and nobody is left to
    // change a role; with it the second waits, finds itself demoted, and is
    // refused.
    it(
      "leaves a super admin when two demote each other at once",
      async () => {
        for (let round = 0; round < 10; round++) {
          await db
            .update(users)
            .set({ role: "SUPER_ADMIN" })
            .where(inArray(users.id, [first.id, second.id]));
          await db
            .delete(auditLog)
            .where(inArray(auditLog.targetId, [first.id, second.id]));

          const results = await Promise.allSettled([
            callerFor(first, "SUPER_ADMIN").member.setRole({
              userId: second.id,
              role: "MEMBER",
            }),
            callerFor(second, "SUPER_ADMIN").member.setRole({
              userId: first.id,
              role: "MEMBER",
            }),
          ]);

          const left = await db
            .select({ id: users.id })
            .from(users)
            .where(
              and(
                inArray(users.id, [first.id, second.id]),
                eq(users.role, "SUPER_ADMIN"),
              ),
            );
          expect(left).toHaveLength(1);
          expect(results.filter((r) => r.status === "fulfilled")).toHaveLength(
            1,
          );
          const refused = results.find((r) => r.status === "rejected");
          expect(refused).toMatchObject({
            reason: {
              code: "FORBIDDEN",
              message: "Super admin access required.",
            },
          });
          const rows = [
            ...(await auditFor("member.set_role", first.id)),
            ...(await auditFor("member.set_role", second.id)),
          ];
          expect(rows).toHaveLength(1);
        }
      },
      SLOW,
    );

    it(
      "refuses a caller whose row is no longer a super admin's, and writes nothing",
      async () => {
        const target = await makeUser("target", "MEMBER");
        const demoted = await makeUser("demoted", "ADMIN");
        await expect(
          callerFor(demoted, "SUPER_ADMIN").member.setRole({
            userId: target.id,
            role: "ADMIN",
          }),
        ).rejects.toMatchObject({ code: "FORBIDDEN" });

        const [row] = await db
          .select({ role: users.role })
          .from(users)
          .where(eq(users.id, target.id));
        expect(row?.role).toBe("MEMBER");
        expect(await auditFor("member.set_role", target.id)).toHaveLength(0);
      },
      SLOW,
    );
  });

  describe("member.revokeSessions", () => {
    it(
      "drops the sessions and logs how many in the same transaction",
      async () => {
        const officer = await makeUser("officer", "ADMIN");
        const target = await makeUser("victim", "MEMBER");
        const idle = await makeUser("idle", "MEMBER");
        const expires = new Date(Date.now() + 86_400_000);
        await db.insert(sessions).values([
          { sessionToken: `a-${suffix}`, userId: target.id, expires },
          { sessionToken: `b-${suffix}`, userId: target.id, expires },
        ]);

        const staff = callerFor(officer, "ADMIN");
        expect(
          await staff.member.revokeSessions({ userId: target.id }),
        ).toEqual({ success: true, revoked: 2 });
        expect(
          await db
            .select()
            .from(sessions)
            .where(eq(sessions.userId, target.id)),
        ).toHaveLength(0);

        const [row] = await auditFor("member.revoke_sessions", target.id);
        expect(row).toMatchObject({
          actorId: officer.id,
          targetType: "member",
          targetLabel: target.email,
          before: null,
          after: { sessions: 2 },
        });

        // A member with none is logged with 0; an id that matches no one is not.
        await staff.member.revokeSessions({ userId: idle.id });
        expect(await auditFor("member.revoke_sessions", idle.id)).toMatchObject(
          [{ after: { sessions: 0 } }],
        );
        expect(
          await staff.member.revokeSessions({ userId: `nobody-${suffix}` }),
        ).toEqual({ success: true, revoked: 0 });
        expect(
          await auditFor("member.revoke_sessions", `nobody-${suffix}`),
        ).toHaveLength(0);
      },
      SLOW,
    );

    it(
      "leaves a super admin's sessions and the log alone when an officer asks",
      async () => {
        const officer = await makeUser("officer-2", "ADMIN");
        const boss = await makeUser("boss", "SUPER_ADMIN");
        await db.insert(sessions).values({
          sessionToken: `boss-${suffix}`,
          userId: boss.id,
          expires: new Date(Date.now() + 86_400_000),
        });

        await expect(
          callerFor(officer, "ADMIN").member.revokeSessions({
            userId: boss.id,
          }),
        ).rejects.toMatchObject({ code: "FORBIDDEN" });
        expect(
          await db.select().from(sessions).where(eq(sessions.userId, boss.id)),
        ).toHaveLength(1);
        expect(await auditFor("member.revoke_sessions", boss.id)).toHaveLength(
          0,
        );
      },
      SLOW,
    );
  });
});
