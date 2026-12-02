export type GuardResult = { ok: true } | { ok: false; reason: string };

const LOCAL_HOSTS = new Set(["localhost", "127.0.0.1", "::1", "[::1]"]);
const OVERRIDES = ["host", "hostaddr", "dbname", "database", "service"];

/**
 * The query's keys, read as Go's url.ParseQuery reads them (the Go guards in
 * sites/backend), or undefined when it cannot be: a `;` in a pair or a bad
 * escape. Go's own Query() drops such a query without a word, so a guard that
 * used it would see no keys where a client sees a `host`.
 */
function queryKeys(rawQuery: string): string[] | undefined {
  const keys: string[] = [];
  for (const pair of rawQuery.split("&")) {
    if (pair === "") continue;
    if (pair.includes(";")) return undefined;
    const eq = pair.indexOf("=");
    const name = eq < 0 ? pair : pair.slice(0, eq);
    const value = eq < 0 ? "" : pair.slice(eq + 1);
    try {
      keys.push(decodeURIComponent(name.replace(/\+/g, " ")));
      decodeURIComponent(value.replace(/\+/g, " "));
    } catch {
      return undefined;
    }
  }
  return keys;
}

/**
 * Refuses to run the test suite against anything but a local scratch database.
 * The string is judged exactly as the child will read it, nothing trimmed, with
 * the same rules as `testdb.Guard` and the MCP server's `buzz_check` in
 * sites/backend. Pure; the repo's .env is never read here, so unlike those it
 * cannot also refuse the production URL by name: a local host is the rule.
 */
export function guardTestDatabase(
  env: Record<string, string | undefined>,
  key = "TEST_DATABASE_URL",
): GuardResult {
  const refuse = (reason: string): GuardResult => ({ ok: false, reason });
  const url = env[key];
  if (!url) return refuse(`${key} is not set.`);
  // Whitespace separates the pairs of a key/value string, so a URL that has it
  // can be read as one by whoever looks at it second.
  if (/\s/.test(url)) return refuse(`${key} has whitespace in it.`);
  const lower = url.toLowerCase();
  let decoded = lower;
  try {
    decoded = decodeURIComponent(lower);
  } catch {
    // A bad escape is refused by the query check or the URL parse below.
  }
  if (lower.includes("neon.tech") || decoded.includes("neon.tech")) {
    return refuse(`${key} points at neon.tech.`);
  }
  // Case-sensitive, as pgconn reads it: POSTGRES://... is a key/value string
  // to pgconn, and URL.protocol would lowercase it into a postgres URL.
  if (!url.startsWith("postgres://") && !url.startsWith("postgresql://")) {
    return refuse(`${key} is not a postgres:// URL.`);
  }
  // A fragment ends the authority for one URL parser and not for another, so
  // `postgres://remote#@localhost/x` names a different host to each.
  if (url.includes("#")) return refuse(`${key} has a # in it.`);
  let parsed: URL;
  try {
    parsed = new URL(url);
  } catch {
    return refuse(`${key} is not a valid URL.`);
  }
  // An empty host would come from PGHOST, which a child may fill from a file.
  const host = parsed.hostname.toLowerCase();
  if (host === "") return refuse(`${key} names no host, or an empty one.`);
  if (!LOCAL_HOSTS.has(host)) {
    return refuse(`${key} host "${host}" is not localhost, 127.0.0.1 or ::1.`);
  }
  // libpq ends the user and password at the first @ before a /, even one in the
  // query, so the query holds no @ and is read strictly. pgx and libpq let the
  // keys in OVERRIDES replace the URL's own host and database, so a local-
  // looking URL could dial anywhere.
  const rawQuery = url.includes("?") ? url.slice(url.indexOf("?") + 1) : "";
  if (rawQuery.includes("@")) return refuse(`${key} has an @ in its query.`);
  const keys = queryKeys(rawQuery);
  if (!keys) return refuse(`${key} has a query that cannot be read.`);
  for (const name of keys) {
    if (OVERRIDES.includes(name.toLowerCase())) {
      return refuse(
        `${key} sets ${name} in the query, which overrides the URL.`,
      );
    }
  }
  return { ok: true };
}
