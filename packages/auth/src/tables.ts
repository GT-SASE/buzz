import { pgTable } from "drizzle-orm/pg-core";
import type { AdapterAccount } from "next-auth/adapters";

import type { UserRole } from "./roles";

/**
 * The four tables Auth.js reads and writes through its Drizzle adapter, and
 * nothing else. The goose migrations (`sites/backend/db/migrations/buzz`) make
 * them; this file only maps their columns, so there is no drizzle-kit and no
 * index or constraint here. `tests/web/auth-tables.test.ts` checks every column
 * against the migrated database.
 *
 * Every other table is the Go backend's: the web reads the public ones with
 * plain SQL (`sites/web/src/data`) and nothing writes them but Go.
 */

export const users = pgTable("buzz_user", (d) => ({
  /**
   * The adapter leaves the id out of an insert when the column has a default,
   * so every new user gets a UUID made here, as they always have. Dropping
   * this would make it send whatever id Auth.js carries instead.
   */
  id: d
    .varchar({ length: 255 })
    .notNull()
    .primaryKey()
    .$defaultFn(() => crypto.randomUUID()),
  name: d.varchar({ length: 255 }),
  /** Stored lowercase. Lookups and the unique index assume that. */
  email: d.varchar({ length: 255 }).notNull(),
  /** No default: Auth.js writes the provider claim. */
  emailVerified: d.timestamp({ mode: "date", withTimezone: true }),
  image: d.varchar({ length: 255 }),
  /**
   * The whole role model, with a database default: the adapter inserts users
   * without knowing this column exists.
   */
  role: d.varchar({ length: 16 }).$type<UserRole>().notNull().default("MEMBER"),
}));

export const accounts = pgTable("buzz_account", (d) => ({
  userId: d
    .varchar({ length: 255 })
    .notNull()
    .references(() => users.id, { onDelete: "cascade" }),
  type: d.varchar({ length: 255 }).$type<AdapterAccount["type"]>().notNull(),
  provider: d.varchar({ length: 255 }).notNull(),
  providerAccountId: d.varchar({ length: 255 }).notNull(),
  refresh_token: d.text(),
  access_token: d.text(),
  expires_at: d.integer(),
  token_type: d.varchar({ length: 255 }),
  scope: d.varchar({ length: 255 }),
  id_token: d.text(),
  session_state: d.varchar({ length: 255 }),
}));

export const sessions = pgTable("buzz_session", (d) => ({
  sessionToken: d.varchar({ length: 255 }).notNull().primaryKey(),
  userId: d
    .varchar({ length: 255 })
    .notNull()
    .references(() => users.id, { onDelete: "cascade" }),
  expires: d.timestamp({ mode: "date", withTimezone: true }).notNull(),
}));

export const verificationTokens = pgTable("buzz_verification_token", (d) => ({
  identifier: d.varchar({ length: 255 }).notNull(),
  token: d.varchar({ length: 255 }).notNull(),
  expires: d.timestamp({ mode: "date", withTimezone: true }).notNull(),
}));
