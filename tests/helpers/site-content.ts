/**
 * A fake buzz_site_content behind the real loader (data/site-content.ts), so a
 * page under test reads sections as it does in production. Call it before the
 * page is imported. A section with no entry in `rows` has never been saved.
 */
import { afterAll, beforeAll, beforeEach, mock } from "bun:test";

export function fakeSiteContent() {
  const rows = new Map<string, unknown>();
  const query = mock(async (_sql: string, params?: unknown[]) => {
    const content = rows.get(String(params?.[0]));
    return { rows: content === undefined ? [] : [{ content }] };
  });
  mock.module("server-only", () => ({}));
  mock.module("next/cache", () => ({
    unstable_cache: <F>(fn: F) => fn,
  }));
  mock.module("@buzz/auth/db", () => ({ pool: { query }, db: {} }));

  const savedUrl = process.env.DATABASE_URL;
  // The loader reads nothing without a database URL; the pool above is the fake.
  beforeAll(() => {
    process.env.DATABASE_URL = "postgres://app@db.example.test/buzz";
  });
  afterAll(() => {
    if (savedUrl === undefined) delete process.env.DATABASE_URL;
    else process.env.DATABASE_URL = savedUrl;
  });
  beforeEach(() => {
    rows.clear();
  });

  return { rows, query };
}
