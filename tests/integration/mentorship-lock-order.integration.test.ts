import { afterAll, beforeAll, describe, expect, it, mock } from "bun:test";
import { stubEnv } from "../helpers/env";

mock.module("../../packages/auth/src/index.ts", () => ({
  auth: async () => null,
  handlers: {},
  signIn: async () => undefined,
  signOut: async () => undefined,
}));

const { db, kinGroups, kinMemberships, mentorshipEnrollments, users } =
  await import("../../packages/db/src/index");
const { createCaller } = await import("../../packages/api/src/root");
// These procedures are in GO, so a call goes to Go unless it is forced back. This
// tests the TypeScript router, which is what the parity harness compares Go against.
stubEnv("BUZZ_FORCE_TS", "*");
const { schoolYear, semester } = await import("../../packages/api/src/terms");
const { eq, inArray, like, sql } = await import("drizzle-orm");

type TestUser = { id: string; email: string; role: "MEMBER" | "ADMIN" };

function callerFor(user: TestUser) {
  return createCaller({
    db,
    session: {
      user: { id: user.id, role: user.role, email: user.email, name: user.id },
      expires: new Date(Date.now() + 86_400_000).toISOString(),
    },
    headers: new Headers(),
  });
}

const SLOW = 120_000;
const ROUNDS = 15;

/**
 * The lock order of the mentorship procedures: the group, then the member's
 * signup, then their seat, in every procedure that takes more than one. An
 * award held the signup and wanted the seat while leaveGroup held the seat and
 * wanted the signup, and Postgres ended one of them with a deadlock (40P01).
 * Each pair runs at once, many times; a deadlock is a rejection here. The Go
 * service keeps the same order and has the same test (officer_locks_test.go).
 */
describe.skipIf(!process.env.DATABASE_URL)("mentorship lock order", () => {
  const suffix = crypto.randomUUID().slice(0, 8);
  const userIds: string[] = [];
  const groupIds: string[] = [];
  const year = schoolYear(new Date());
  const term = semester(new Date());
  let officer: TestUser;
  let other: TestUser;
  let ada: TestUser;
  let bea: TestUser;
  let g1 = "";
  let g2 = "";

  async function makeUser(label: string, role: TestUser["role"]) {
    const id = `lock-${label}-${suffix}`;
    const email = `${id}@vitest.local`;
    await db.insert(users).values({ id, email, role, name: label });
    userIds.push(id);
    return { id, email, role } satisfies TestUser;
  }

  /** Ada and Bea signed up, enrolled, with no points, seated in g1. */
  async function reset() {
    // The limiters count a minute; these calls come faster than they allow.
    await db.execute(
      sql`delete from buzz_rate_limit where ${like(sql`key`, `%${suffix}`)}`,
    );
    await db
      .delete(kinMemberships)
      .where(inArray(kinMemberships.userId, [ada.id, bea.id]));
    await db
      .delete(mentorshipEnrollments)
      .where(inArray(mentorshipEnrollments.userId, [ada.id, bea.id]));
    await db.insert(mentorshipEnrollments).values(
      [ada, bea].map((user) => ({
        userId: user.id,
        year,
        role: "mentee" as const,
        status: "enrolled" as const,
        enrolledAt: new Date(),
      })),
    );
    await db.insert(kinMemberships).values(
      [ada, bea].map((user) => ({
        userId: user.id,
        semester: term,
        groupId: g1,
      })),
    );
  }

  async function makeGroup(name: string) {
    const [row] = await db
      .insert(kinGroups)
      .values({ name: `${name} ${suffix}`, year, semester: term })
      .returning({ id: kinGroups.id });
    groupIds.push(row!.id);
    return row!.id;
  }

  const totalOf = async (user: TestUser) =>
    (
      await db
        .select({ points: mentorshipEnrollments.points })
        .from(mentorshipEnrollments)
        .where(eq(mentorshipEnrollments.userId, user.id))
    )[0]?.points;

  const seatOf = async (user: TestUser) =>
    (
      await db
        .select({ groupId: kinMemberships.groupId })
        .from(kinMemberships)
        .where(eq(kinMemberships.userId, user.id))
    )[0]?.groupId;

  beforeAll(async () => {
    officer = await makeUser("officer", "ADMIN");
    other = await makeUser("other", "ADMIN");
    ada = await makeUser("ada", "MEMBER");
    bea = await makeUser("bea", "MEMBER");
    g1 = await makeGroup("Hive");
    g2 = await makeGroup("Comb");
  }, SLOW);

  afterAll(async () => {
    await db
      .delete(mentorshipEnrollments)
      .where(inArray(mentorshipEnrollments.userId, userIds));
    await db.delete(kinGroups).where(inArray(kinGroups.id, groupIds));
    await db.delete(users).where(inArray(users.id, userIds));
  }, SLOW);

  it(
    "awardPoints and leaveGroup for one member",
    async () => {
      for (let round = 0; round < ROUNDS; round++) {
        await reset();
        await Promise.all([
          callerFor(officer).mentorship.awardPoints({
            userId: ada.id,
            points: 3,
          }),
          callerFor(ada).mentorship.leaveGroup(),
        ]);
        expect(await seatOf(ada)).toBeUndefined();
        expect(await totalOf(ada)).toBe(3);
      }
    },
    SLOW,
  );

  it(
    "awardGroupPoints and leaveGroup",
    async () => {
      for (let round = 0; round < ROUNDS; round++) {
        await reset();
        await Promise.all([
          callerFor(officer).mentorship.awardGroupPoints({
            groupId: g1,
            points: 2,
          }),
          callerFor(ada).mentorship.leaveGroup(),
        ]);
        expect(await totalOf(bea)).toBe(2);
        // Paid if her seat was still there when the group was, never twice.
        expect([0, 2]).toContain((await totalOf(ada))!);
      }
    },
    SLOW,
  );

  it(
    "awardPoints and assignGroup taking a member out, and setStatus",
    async () => {
      for (let round = 0; round < ROUNDS; round++) {
        await reset();
        await Promise.all([
          callerFor(officer).mentorship.awardPoints({
            userId: ada.id,
            points: 3,
          }),
          callerFor(other).mentorship.assignGroup({
            userId: ada.id,
            groupId: null,
          }),
          callerFor(other).mentorship.setStatus({
            userId: bea.id,
            status: "withdrawn",
          }),
          callerFor(officer).mentorship.awardPoints({
            userId: bea.id,
            points: 3,
          }),
        ]);
        expect(await seatOf(ada)).toBeUndefined();
        expect(await seatOf(bea)).toBeUndefined();
        expect(await totalOf(ada)).toBe(3);
        expect(await totalOf(bea)).toBe(3);
      }
    },
    SLOW,
  );

  it(
    "awardGroupPoints and awardPoints, and two awardGroupPoints",
    async () => {
      for (let round = 0; round < ROUNDS; round++) {
        await reset();
        await Promise.all([
          callerFor(officer).mentorship.awardGroupPoints({
            groupId: g1,
            points: 2,
          }),
          callerFor(other).mentorship.awardGroupPoints({
            groupId: g1,
            points: 2,
          }),
          callerFor(other).mentorship.awardPoints({
            userId: ada.id,
            points: 3,
          }),
        ]);
        expect(await totalOf(ada)).toBe(7);
        expect(await totalOf(bea)).toBe(4);
      }
    },
    SLOW,
  );

  it(
    "assignGroup to another group and awardPoints",
    async () => {
      for (let round = 0; round < ROUNDS; round++) {
        await reset();
        await Promise.all([
          callerFor(officer).mentorship.awardPoints({
            userId: ada.id,
            points: 3,
          }),
          callerFor(other).mentorship.assignGroup({
            userId: ada.id,
            groupId: g2,
          }),
        ]);
        expect(await seatOf(ada)).toBe(g2);
        expect(await totalOf(ada)).toBe(3);
      }
    },
    SLOW,
  );

  it(
    "joinGroup and deleteGroup",
    async () => {
      for (let round = 0; round < ROUNDS; round++) {
        await reset();
        const doomed = await makeGroup(`Doomed ${round}`);
        await db
          .delete(kinMemberships)
          .where(eq(kinMemberships.userId, ada.id));
        await db
          .update(mentorshipEnrollments)
          .set({ status: "interested", enrolledAt: null })
          .where(eq(mentorshipEnrollments.userId, ada.id));
        const results = await Promise.allSettled([
          callerFor(ada).mentorship.joinGroup({ groupId: doomed }),
          callerFor(other).mentorship.deleteGroup({ id: doomed }),
        ]);
        // The join may find the group gone, and nothing else may fail.
        for (const result of results) {
          if (result.status === "rejected") {
            expect((result.reason as { code?: string }).code).toBe("NOT_FOUND");
          }
        }
        expect(await seatOf(ada)).toBeUndefined();
      }
    },
    SLOW,
  );
});
