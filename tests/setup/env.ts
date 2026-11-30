import { guardTestDatabase } from "../../packages/mcp/src/checks";

/**
 * Tests read TEST_DATABASE_URL only, from the shell that started them. The
 * repo-root .env holds the deployment's secrets and is never loaded here, so
 * no test can see them. DATABASE_URL is cleared so nothing can fall back to
 * the deployment's database; unset means the DB suites skip. A set URL must
 * name a local scratch database, or the run stops before any test starts.
 */
const testDatabaseUrl = process.env.TEST_DATABASE_URL;
if (testDatabaseUrl) {
  const guard = guardTestDatabase(process.env, undefined);
  if (!guard.ok) throw new Error(`Refusing to run tests: ${guard.reason}`);
  process.env.DATABASE_URL = testDatabaseUrl;
} else {
  delete process.env.DATABASE_URL;
}

/**
 * No test sends real mail or posts to a real channel. A test that exercises
 * sending stubs these itself, against a mocked transport or `fetch`.
 */
for (const name of [
  "GMAIL_USER",
  "GMAIL_APP_PASSWORD",
  "MAIL_REPLY_TO",
  "NOTIFY_DISCORD_WEBHOOK_URL",
]) {
  delete process.env[name];
}

/**
 * Check-in codes are signed with a key derived from this; set one for tests.
 * Built at run time, so no literal in the source looks like a credential; the Go
 * tests build the same value.
 */
process.env.AUTH_SECRET ??= "test-auth-secret-".repeat(2) + "0123456789";
