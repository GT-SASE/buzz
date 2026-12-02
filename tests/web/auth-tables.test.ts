/**
 * `packages/auth/src/tables.ts` maps the four tables Auth.js uses, and nothing
 * checks it but this: the goose migrations make the tables, and drizzle-kit is
 * gone. A column the mapping names wrongly (or lacks) would only fail when a
 * member signs in. Runs against a real Postgres (TEST_DATABASE_URL, migrated by
 * goose: `bun run db:migrate`).
 */
import { describe, expect, it } from "bun:test";
import { getTableConfig, type PgTable } from "drizzle-orm/pg-core";

import {
  accounts,
  sessions,
  users,
  verificationTokens,
} from "../../packages/auth/src/tables";

const enabled = Boolean(process.env.DATABASE_URL);

const mapped: [string, PgTable][] = [
  ["buzz_user", users],
  ["buzz_account", accounts],
  ["buzz_session", sessions],
  ["buzz_verification_token", verificationTokens],
];

/** Postgres's own spelling of a type, as Drizzle spells it. */
const asDrizzle = (type: string) =>
  type.replace("character varying", "varchar");

describe.skipIf(!enabled)("the Auth.js tables on a migrated database", () => {
  it.each(mapped)(
    "%s has the columns tables.ts maps, as it maps them",
    async (name, table) => {
      const { pool } = await import("../../packages/auth/src/db");
      const { rows } = await pool.query<{
        name: string;
        type: string;
        notNull: boolean;
      }>(
        `select a.attname as name,
              format_type(a.atttypid, a.atttypmod) as type,
              a.attnotnull as "notNull"
       from pg_attribute a
       join pg_class c on c.oid = a.attrelid
       join pg_namespace n on n.oid = c.relnamespace
       where n.nspname = 'public' and c.relname = $1
         and a.attnum > 0 and not a.attisdropped
       order by a.attname`,
        [name],
      );
      expect(rows.length, `${name} is in the database`).toBeGreaterThan(0);

      const actual = rows.map((row) => ({
        name: row.name,
        type: asDrizzle(row.type),
        notNull: row.notNull,
      }));
      const config = getTableConfig(table);
      expect(config.name).toBe(name);
      const expected = config.columns
        .map((column) => ({
          name: column.name,
          type: column.getSQLType(),
          notNull: column.notNull,
        }))
        .sort((a, b) => (a.name < b.name ? -1 : 1));
      expect(expected).toEqual(actual);
    },
  );

  it("defaults a new user to MEMBER in the database", async () => {
    const { pool } = await import("../../packages/auth/src/db");
    const { rows } = await pool.query<{ def: string }>(
      `select pg_get_expr(d.adbin, d.adrelid) as def
       from pg_attrdef d
       join pg_attribute a on a.attrelid = d.adrelid and a.attnum = d.adnum
       join pg_class c on c.oid = d.adrelid
       where c.relname = 'buzz_user' and a.attname = 'role'`,
    );
    // The adapter inserts users without knowing this column exists.
    expect(rows[0]?.def).toContain("MEMBER");
  });
});
