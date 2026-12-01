/**
 * What the bot's migrations leave behind, as the schema the bot runs on. The old
 * Drizzle history is gone: one goose baseline makes the whole schema, so these cases
 * check the result and not the way to it.
 */

import type { PGlite } from "@electric-sql/pglite";
import { afterAll, beforeAll, describe, expect, it } from "bun:test";
import { HOOK_TIMEOUT_MS, createMigratedDb } from "./harness.ts";

let fresh: PGlite;

beforeAll(async () => {
  fresh = await createMigratedDb();
  // The test support's stand-in for the steps a trigger used to make is not part of the schema.
  await fresh.exec(`
    DROP TRIGGER test_seed_steps ON discord_bot.events;
    DROP FUNCTION discord_bot.test_seed_steps();
  `);
}, HOOK_TIMEOUT_MS);

afterAll(async () => {
  await fresh.close();
});

describe("row_versions", () => {
  it("stamps a new row with its transaction", async () => {
    await fresh.exec(`
      BEGIN;
      INSERT INTO discord_bot.row_versions (source_table, operation, row_id, old_row)
        VALUES ('tasks', 'UPDATE', 'b', '{"state": 1}');
      COMMIT;
    `);
    const { rows } = await fresh.query<{ n: number; stamped: number }>(
      `SELECT count(*)::int AS n, count(xid)::int AS stamped
       FROM discord_bot.row_versions WHERE row_id = 'b'`,
    );
    expect(rows).toEqual([{ n: 1, stamped: 1 }]);
  });

  it("lets a row come back to an earlier state in a later transaction", async () => {
    for (const state of [1, 2, 1]) {
      await fresh.query(
        `INSERT INTO discord_bot.row_versions (source_table, operation, row_id, old_row)
         VALUES ('tasks', 'UPDATE', 'c', $1::jsonb)`,
        [JSON.stringify({ state })],
      );
    }
    const { rows } = await fresh.query<{ n: number }>(
      "SELECT count(*)::int AS n FROM discord_bot.row_versions WHERE row_id = 'c'",
    );
    expect(rows[0]?.n).toBe(3);
  });
});

describe("the baseline", () => {
  const one = async (sql: string) =>
    (await fresh.query<{ n: number }>(sql)).rows[0]?.n;

  it("has no trigger and no function in discord_bot: the bot writes its own history", async () => {
    expect(
      await one(`SELECT count(*)::int AS n FROM pg_trigger g
        JOIN pg_class c ON c.oid = g.tgrelid
        WHERE c.relnamespace = 'discord_bot'::regnamespace AND NOT g.tgisinternal`),
    ).toBe(0);
    expect(
      await one(`SELECT count(*)::int AS n FROM pg_proc
        WHERE pronamespace = 'discord_bot'::regnamespace`),
    ).toBe(0);
  });
});
