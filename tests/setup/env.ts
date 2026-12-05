import { guardTestDatabase } from "./guard";

/**
 * Tests read TEST_DATABASE_URL only, from the shell that started them. The
 * repo-root .env holds the deployment's secrets and is never loaded here, so
 * no test can see them. DATABASE_URL is cleared so nothing can fall back to
 * the deployment's database; unset means the DB suites skip. A set URL must
 * name a local scratch database, or the run stops before any test starts.
 */
const testDatabaseUrl = process.env.TEST_DATABASE_URL;
if (testDatabaseUrl) {
  const guard = guardTestDatabase(process.env);
  if (!guard.ok) throw new Error(`Refusing to run tests: ${guard.reason}`);
  process.env.DATABASE_URL = testDatabaseUrl;
} else {
  delete process.env.DATABASE_URL;
}

/**
 * next.config.ts sets the site's origin for the app (sites/web/public-config.ts);
 * a test has no config, so it gets one fixed origin, whatever SITE_URL holds in
 * the shell or in CI.
 */
process.env.NEXT_PUBLIC_SITE_URL = "https://buzz.example";
