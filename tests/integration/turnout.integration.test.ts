import { afterAll, beforeAll, describe, expect, it, mock } from "bun:test";
import { stubEnv } from "../helpers/env";

// Same harness as check-in.integration.test.ts: stub next-auth, import by path.
mock.module("../../packages/auth/src/index.ts", () => ({
  auth: async () => null,
  handlers: {},
  signIn: async () => undefined,
  signOut: async () => undefined,
}));

const { db, eventCheckIns, eventRsvps, events, users } =
  await import("../../packages/db/src/index");
const { createCaller } = await import("../../packages/api/src/root");
// These procedures are in GO, so a call goes to Go unless it is forced back. This
// tests the TypeScript router, which is what the parity harness compares Go against.
stubEnv("BUZZ_FORCE_TS", "*");
const { eq, inArray } = await import("drizzle-orm");

const SLOW = 30_000;
const HOUR_MS = 60 * 60 * 1000;
const CODE_ALPHABET = "23456789ABCDEFGHJKMNPQRSTVWXYZ";

function randomCode() {
  const bytes = new Uint8Array(8);
  crypto.getRandomValues(bytes);
  return Array.from(bytes, (byte) => CODE_ALPHABET[byte % 30]).join("");
}

type TestUser = { id: string; email: string; role: "MEMBER" | "ADMIN" };

function callerFor(user: TestUser) {
  return createCaller({
    db,
    session: {
      user: { id: user.id, role: user.role, email: user.email, name: "vitest" },
      expires: new Date(Date.now() + 24 * HOUR_MS).toISOString(),
    },
    headers: new Headers(),
  });
}

describe.skipIf(!process.env.DATABASE_URL)("chapter.turnout", () => {
  const suffix = crypto.randomUUID().slice(0, 8);
  const userIds: string[] = [];
  const eventIds: string[] = [];
  const id = { first: "", second: "", upcoming: "", archived: "" };
  let admin: TestUser;

  async function makeUser(tag: string, role: "MEMBER" | "ADMIN") {
    const [row] = await db
      .insert(users)
      .values({
        email: `vitest-turnout-${tag}-${suffix}@example.invalid`,
        name: `vitest ${tag}`,
        role,
      })
      .returning();
    if (!row) throw new Error(`could not create the ${tag} test user`);
    userIds.push(row.id);
    return { id: row.id, email: row.email, role } satisfies TestUser;
  }

  beforeAll(async () => {
    admin = await makeUser("officer", "ADMIN");
    const alex = await makeUser("alex", "MEMBER");
    const sam = await makeUser("sam", "MEMBER");
    const now = Date.now();
    const rows = await db
      .insert(events)
      .values([
        {
          title: "vitest turnout first",
          startsAt: new Date(now - 72 * HOUR_MS),
          checkInCode: randomCode(),
          createdById: admin.id,
        },
        {
          title: "vitest turnout second",
          startsAt: new Date(now - 24 * HOUR_MS),
          checkInCode: randomCode(),
          createdById: admin.id,
        },
        {
          // Sam came to this one, but an archived event counts for nothing:
          // it is not on the chart and does not make Sam "returning".
          title: "vitest turnout archived",
          startsAt: new Date(now - 96 * HOUR_MS),
          checkInCode: randomCode(),
          createdById: admin.id,
          archivedAt: new Date(),
        },
        {
          title: "vitest turnout upcoming",
          startsAt: new Date(now + 48 * HOUR_MS),
          checkInCode: randomCode(),
          createdById: admin.id,
        },
      ])
      .returning({ id: events.id, title: events.title });
    for (const row of rows) {
      eventIds.push(row.id);
      if (row.title.endsWith("first")) id.first = row.id;
      if (row.title.endsWith("second")) id.second = row.id;
      if (row.title.endsWith("upcoming")) id.upcoming = row.id;
      if (row.title.endsWith("archived")) id.archived = row.id;
    }

    // Alex comes to both; Sam only to the second. So the second event has one
    // returning member and one first-timer.
    await db.insert(eventCheckIns).values([
      {
        eventId: id.archived,
        userId: sam.id,
        pointsEarned: 10,
        checkedInAt: new Date(now - 96 * HOUR_MS),
      },
      {
        eventId: id.first,
        userId: alex.id,
        pointsEarned: 10,
        checkedInAt: new Date(now - 72 * HOUR_MS),
      },
      {
        eventId: id.second,
        userId: alex.id,
        pointsEarned: 10,
        checkedInAt: new Date(now - 24 * HOUR_MS),
      },
      {
        eventId: id.second,
        userId: sam.id,
        pointsEarned: 10,
        checkedInAt: new Date(now - 24 * HOUR_MS),
      },
    ]);
    await db.insert(eventRsvps).values([
      { eventId: id.upcoming, userId: alex.id },
      { eventId: id.upcoming, userId: sam.id },
    ]);
  }, SLOW);

  afterAll(async () => {
    if (eventIds.length > 0) {
      await db.delete(eventRsvps).where(inArray(eventRsvps.eventId, eventIds));
      await db
        .delete(eventCheckIns)
        .where(inArray(eventCheckIns.eventId, eventIds));
      await db.delete(events).where(inArray(events.id, eventIds));
    }
    if (userIds.length > 0) {
      await db.delete(users).where(inArray(users.id, userIds));
    }
  }, SLOW);

  it("splits each event into first-timers and returning members, oldest first", async () => {
    const result = await callerFor(admin).chapter.turnout({ period: "all" });
    const mine = result.events.filter((row) => eventIds.includes(row.id));

    expect(mine.map((row) => row.id)).toEqual([id.first, id.second]);
    expect(mine[0]).toMatchObject({
      checkIns: 1,
      firstTimers: 1,
      returning: 0,
    });
    expect(mine[1]).toMatchObject({
      checkIns: 2,
      firstTimers: 1,
      returning: 1,
    });
  });

  it("counts RSVPs for upcoming events", async () => {
    const result = await callerFor(admin).chapter.turnout({ period: "all" });
    expect(result.upcoming.find((row) => row.id === id.upcoming)?.rsvps).toBe(
      2,
    );
  });

  it("is officers only", async () => {
    const member = { ...admin, role: "MEMBER" as const };
    await expect(
      callerFor(member).chapter.turnout({ period: "all" }),
    ).rejects.toMatchObject({ code: "FORBIDDEN" });
  });
});

describe.skipIf(!process.env.DATABASE_URL)(
  "chapter stats for uncapped zero-point events",
  () => {
    const suffix = crypto.randomUUID().slice(0, 8);
    let admin: TestUser;
    let memberId = "";
    let eventId = "";

    beforeAll(async () => {
      const [officer] = await db
        .insert(users)
        .values({
          email: `vitest-uncapped-officer-${suffix}@example.invalid`,
          name: "vitest officer",
          role: "ADMIN",
        })
        .returning();
      const [member] = await db
        .insert(users)
        .values({
          email: `vitest-uncapped-member-${suffix}@example.invalid`,
          name: "vitest member",
          role: "MEMBER",
        })
        .returning();
      if (!officer || !member) throw new Error("could not create test users");
      admin = { id: officer.id, email: officer.email, role: "ADMIN" };
      memberId = member.id;

      // Check-in was turned off after people came. Uncapped events never bump
      // currentCheckIns, so only the check-in rows say the event happened.
      const [event] = await db
        .insert(events)
        .values({
          title: "vitest uncapped zero-point",
          startsAt: new Date(Date.now() - 24 * HOUR_MS),
          checkInCode: randomCode(),
          createdById: admin.id,
          pointsValue: 0,
          checkInEnabled: false,
        })
        .returning({ id: events.id });
      if (!event) throw new Error("could not create the test event");
      eventId = event.id;
      await db.insert(eventCheckIns).values({
        eventId,
        userId: memberId,
        pointsEarned: 0,
        checkedInAt: new Date(Date.now() - 24 * HOUR_MS),
      });
    }, SLOW);

    afterAll(async () => {
      if (eventId) {
        await db
          .delete(eventCheckIns)
          .where(eq(eventCheckIns.eventId, eventId));
        await db.delete(events).where(eq(events.id, eventId));
      }
      await db.delete(users).where(inArray(users.id, [admin.id, memberId]));
    }, SLOW);

    it("still counts the event in chapter.attendance", async () => {
      const result = await callerFor(admin).chapter.attendance({
        period: "all",
      });
      expect(result.series.find((row) => row.id === eventId)?.checkIns).toBe(1);
    });

    it("still counts the event in chapter.turnout", async () => {
      const result = await callerFor(admin).chapter.turnout({ period: "all" });
      expect(result.events.find((row) => row.id === eventId)?.checkIns).toBe(1);
    });
  },
);
