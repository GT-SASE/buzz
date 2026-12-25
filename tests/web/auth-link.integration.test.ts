/**
 * One Google identity per user. Auth.js links an account it has never seen to
 * the user its flow resolved (the session's user, the user with the same email,
 * or a new one) and passes that user's id to the adapter's `linkAccount`. This
 * runs the real adapter against a real Postgres (TEST_DATABASE_URL, migrated by
 * goose: `bun run db:migrate`) with the call each branch makes, and checks that
 * a user who already has a Google account refuses a second. It seeds rows with
 * ids of its own and removes them after.
 */
import { afterAll, beforeAll, describe, expect, it } from "bun:test";

import type * as Config from "../../packages/auth/src/config";
import type * as Db from "../../packages/auth/src/db";

const enabled = Boolean(process.env.DATABASE_URL);

const run = `lnk${Math.random().toString(36).slice(2, 8)}`;
const id = (name: string) => `${run}-${name}`;

describe.skipIf(!enabled)("linking an account on a real database", () => {
  let pool: typeof Db.pool;
  let authConfig: typeof Config.authConfig;

  const users = {
    holder: id("holder"), // already has a Google account
    seeded: id("seeded"), // an officer seeded into the database: none yet
    other: id("other"), // another user with a Google account
    github: id("github"), // has an account from a different provider only
    removed: id("removed"), // the anonymous row a removed account leaves
  };

  const link = (userId: string, provider: string, providerAccountId: string) =>
    authConfig.adapter.linkAccount({
      userId,
      provider,
      providerAccountId,
      type: "oidc",
    });

  const subsOf = async (userId: string, provider = "google") =>
    (
      await pool.query<{ providerAccountId: string }>(
        `select "providerAccountId" from buzz_account
         where "userId" = $1 and provider = $2 order by "providerAccountId"`,
        [userId, provider],
      )
    ).rows.map((row) => row.providerAccountId);

  async function cleanup() {
    await pool.query(`delete from buzz_user where id like $1`, [`${run}-%`]);
  }

  beforeAll(async () => {
    ({ pool } = await import("../../packages/auth/src/db"));
    ({ authConfig } = await import("../../packages/auth/src/config"));
    await cleanup();
    for (const user of Object.values(users)) {
      await pool.query(`insert into buzz_user (id, email) values ($1, $2)`, [
        user,
        `${user}@example.test`,
      ]);
    }
    await pool.query(
      `insert into buzz_account ("userId", type, provider, "providerAccountId")
       values ($1, 'oidc', 'google', $2),
              ($3, 'oidc', 'google', $4),
              ($5, 'oidc', 'github', $6)`,
      [
        users.holder,
        id("holder-sub"),
        users.other,
        id("other-sub"),
        users.github,
        id("github-sub"),
      ],
    );
  });

  afterAll(async () => {
    if (pool) await cleanup();
  });

  it("links a Google account to a user who has none (a new user, or a seeded officer matched by email)", async () => {
    await link(users.seeded, "google", id("seeded-sub"));
    expect(await subsOf(users.seeded)).toEqual([id("seeded-sub")]);
  });

  it("refuses a second Google account for a user who has one (an extra link from a live session, or an email match)", async () => {
    await expect(
      link(users.holder, "google", id("thief-sub")),
    ).rejects.toMatchObject({ type: "OAuthAccountNotLinked" });
    expect(await subsOf(users.holder)).toEqual([id("holder-sub")]);
  });

  it("does not let another user's account, or this user's other provider, block a link", async () => {
    await link(users.github, "google", id("github-user-sub"));
    expect(await subsOf(users.github)).toEqual([id("github-user-sub")]);
    expect(await subsOf(users.other)).toEqual([id("other-sub")]);
  });

  it("neither links nor signs in a removed account", async () => {
    // What a sign-in under way during a removal does: it found the row first.
    await pool.query(`update buzz_user set email = $2 where id = $1`, [
      users.removed,
      `removed-${run}@removed.invalid`,
    ]);
    await expect(
      link(users.removed, "google", id("removed-sub")),
    ).rejects.toMatchObject({ type: "OAuthAccountNotLinked" });
    expect(await subsOf(users.removed)).toEqual([]);

    for (const user of [users.removed, users.holder]) {
      await pool.query(
        `insert into buzz_session ("sessionToken", "userId", expires)
         values ($1, $2, now() + interval '1 day')`,
        [`${user}-session`, user],
      );
    }
    const read = async (user: string) =>
      (await authConfig.adapter.getSessionAndUser?.(`${user}-session`))?.user
        .id ?? null;
    expect(await read(users.removed)).toBeNull();
    expect(await read(users.holder)).toBe(users.holder);
  });

  it("keeps the rest of the Drizzle adapter", async () => {
    const found = await authConfig.adapter.getUserByAccount?.({
      provider: "google",
      providerAccountId: id("holder-sub"),
    });
    expect(found?.id).toBe(users.holder);
  });
});
