import { afterAll, describe, expect, it } from "bun:test";

import { record } from "../../packages/api/src/backend/forward";
import { db, parityDiffs } from "../../packages/db/src/index";

const { like, sql } = await import("drizzle-orm");

/**
 * `buzz_parity_diff` holds one row per distinct difference, counted: a call
 * that always differs adds a count, never a row.
 */
describe.skipIf(!process.env.DATABASE_URL)("buzz_parity_diff", () => {
  const prefix = `parity-test-${crypto.randomUUID().slice(0, 8)}`;
  const path = `${prefix}.proc`;
  const rows = () =>
    db
      .select()
      .from(parityDiffs)
      .where(like(parityDiffs.path, `${prefix}%`));

  afterAll(async () => {
    await db.delete(parityDiffs).where(like(parityDiffs.path, `${prefix}%`));
  });

  it("counts a repeated difference instead of adding a row", async () => {
    const diff = {
      kind: "output" as const,
      fields: ["items[].startsAt", "name"],
    };
    await record(db, path, diff, "user-1");
    await record(db, path, diff, "user-2");

    const found = await rows();
    expect(found).toHaveLength(1);
    expect(found[0]).toMatchObject({
      path,
      kind: "output",
      fields: ["items[].startsAt", "name"],
      count: 2,
      userId: "user-2",
    });
    expect(found[0]!.lastSeenAt.getTime()).toBeGreaterThanOrEqual(
      found[0]!.firstSeenAt.getTime(),
    );
  });

  it("keeps a different set of fields, or a different kind, apart", async () => {
    await record(db, path, { kind: "output", fields: ["name"] }, undefined);
    await record(db, path, { kind: "error", fields: ["code"] }, undefined);
    expect(await rows()).toHaveLength(3);
  });

  it("refuses a kind it does not know", async () => {
    const insert = async () => {
      await db.execute(
        sql`insert into buzz_parity_diff (path, kind, fields) values (${path}, 'other', '{}')`,
      );
    };
    await expect(insert()).rejects.toThrow();
  });
});
