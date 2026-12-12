// Seeds a scratch database at a realistic volume, then EXPLAINs every buzz query
// and says which ones scan a big table in full, sort a big set, or walk a whole
// index because the filter is not on its first column.
//
//   TEST_DATABASE_URL=<local scratch db, migrated> bun scripts/explain-sweep.mjs
//     [--seed]          EMPTIES every buzz_ table, seeds the volume below, then
//                       VACUUM ANALYZE (scratch databases only)
//     [--time]          also run each flagged query for real (EXPLAIN ANALYZE,
//                       median of 7, each rolled back) and print its time
//     [--plans <file>]  write every plan there
//     [--only <text>]   only queries whose name contains it (case-insensitive)
//
// Queries come from the generated Go (sites/backend/internal/db/buzz, one
// `-- name:` constant each, parameters as $n), the dynamic audit lists in
// sites/backend/internal/rpc/audit, and the template literals of the web's
// plain-SQL loaders (sites/web/src/data). Each is prepared and planned for
// values chosen below (plan_cache_mode = force_custom_plan, as the pgx pool and
// node-postgres plan), so a plan is the one a call with such values gets.
// Read the output as a list of candidates, not a verdict: a seq scan under a
// LIMIT or of a small side of a join can be the right plan.
import { createHash } from "node:crypto";
import { readdirSync, readFileSync, writeFileSync } from "node:fs";
import { SQL } from "bun";

import { guardTestDatabase } from "../tests/setup/guard.ts";

const BIG = 1000; // rows: a table or sort under this is not worth a flag

const args = process.argv.slice(2);
const flag = (name) => args.includes(name);
const value = (name) => args[args.indexOf(name) + 1];

const guard = guardTestDatabase(process.env);
if (!guard.ok) throw new Error(guard.reason);
// Bun SQL reads a `path` query key as a Unix socket and ignores the host, and
// sends every other key to the server, so a query string could point this past
// the guard (a socket forwarded to a remote server). Only sslmode may stay.
const extra = [...new URL(process.env.TEST_DATABASE_URL).searchParams.keys()];
if (extra.some((key) => key !== "sslmode")) {
  throw new Error(
    `TEST_DATABASE_URL may carry only sslmode, not ${extra.join(", ")}`,
  );
}
const sql = new SQL(process.env.TEST_DATABASE_URL);

// The same id the seed writes: md5 read as a uuid, e.g. id("u", 5) is user 5.
const id = (kind, n) =>
  createHash("md5")
    .update(kind + n)
    .digest("hex")
    .replace(/(.{8})(.{4})(.{4})(.{4})(.{12})/, "$1-$2-$3-$4-$5");
const ID = (kind) => `md5('${kind}' || i)::uuid::text`;

async function seed() {
  const tables = (
    await sql`select tablename from pg_tables where schemaname = 'public' and tablename like 'buzz\\_%'`
  ).map((t) => `public.${t.tablename}`);
  // Last line of defence before emptying anything: a scratch database holds
  // nothing but this seed's members, so any other address means a real one.
  const [{ real }] =
    await sql`select count(*)::int as real from buzz_user where email !~ '^member[0-9]+@gatech[.]edu$'`;
  if (real > 0) {
    throw new Error(
      `refusing to empty a database with ${real} member(s) this seed did not write`,
    );
  }
  await sql.unsafe(`truncate ${tables.join(", ")} cascade`);
  // The outbox of election announcements stays empty: only Go may name it
  // (tests/repo/go-only-tables.test.ts), and it holds a few rows at most.
  // Ids are md5 uuids (random, like production's). Counts: 3k users, 500 events
  // (485 past), 30k check-ins and as many ledger rows, 3k RSVPs, 500 waitlist
  // rows, 20k audit rows, 5 elections of 400 roll rows, 8 positions and 240
  // voters a position, 5k rate-limit rows. Attendance is uniform over members.
  const steps = [
    `insert into buzz_user (id, name, email, "emailVerified", role)
     select ${ID("u")}, 'Member ' || i, 'member' || i || '@gatech.edu', now(),
            case when i < 3 then 'SUPER_ADMIN' when i < 12 then 'ADMIN' else 'MEMBER' end
     from generate_series(0, 2999) i`,
    `insert into buzz_account ("userId", type, provider, "providerAccountId")
     select ${ID("u")}, 'oidc', 'google', 'g' || i from generate_series(0, 2999) i`,
    `insert into buzz_session ("sessionToken", "userId", expires)
     select md5('s' || i), ${ID("u")}, now() + (i % 40 - 10) * interval '1 day' from generate_series(0, 1999) i`,
    `insert into buzz_event (id, title, "startsAt", "checkInCode", "maxCheckIns", "archivedAt", "createdById")
     select ${ID("e")}, 'Event ' || i, now() + interval '60 days' - (499 - i) * interval '3.7 days',
            substr(md5('c' || i), 1, 12), case when i % 5 = 0 or i >= 480 then 60 end,
            case when i % 25 = 0 then now() end, md5('u' || (i % 12))::uuid::text
     from generate_series(0, 499) i`,
    `insert into buzz_event_check_in ("eventId", "userId", method, "pointsEarned", "actedByUserId", "checkedInAt")
     select md5('e' || (i % 480))::uuid::text, md5('u' || ((i / 480 * 47 + i % 480 * 13) % 3000))::uuid::text,
            case when i % 20 = 0 then 'manual' else 'code' end, 10,
            case when i % 20 = 0 then md5('u1')::uuid::text end,
            e."startsAt" + (i / 480) * interval '1 minute'
     from generate_series(0, 29999) i join buzz_event e on e.id = md5('e' || (i % 480))::uuid::text`,
    `insert into buzz_points_ledger ("userId", delta, reason, source, "eventId", at)
     select "userId", "pointsEarned", 'Checked in', case when method = 'manual' then 'manual_check_in' else 'check_in' end,
            "eventId", "checkedInAt" from buzz_event_check_in`,
    `insert into buzz_points_ledger ("userId", delta, reason, source, "eventId", at)
     select "userId", -"pointsEarned", 'Removed', 'check_in_removed', "eventId", "checkedInAt" + interval '1 day'
     from buzz_event_check_in where id in (select id from buzz_event_check_in order by id limit 300)`,
    `insert into buzz_points_ledger ("userId", delta, reason, source, at)
     select ${ID("u")}, 5 + i % 10, 'Kin award', case when i < 200 then 'kin_award' else 'opening_balance' end,
            now() - i * interval '1 day' from generate_series(0, 249) i`,
    `insert into buzz_event_rsvp ("eventId", "userId")
     select md5('e' || (470 + i % 30))::uuid::text, md5('u' || ((i / 30 * 61 + i % 30 * 7) % 3000))::uuid::text
     from generate_series(0, 2999) i`,
    `insert into buzz_event_waitlist ("eventId", "userId", "createdAt")
     select md5('e' || (490 + i % 10))::uuid::text, md5('u' || ((i / 10 * 53 + i % 10 * 17 + 1500) % 3000))::uuid::text,
            now() - (500 - i) * interval '1 minute'
     from generate_series(0, 499) i`,
    `insert into buzz_event_series_member ("eventId", "seriesId", cadence, position)
     select ${ID("e")}, 'series' || i / 10, 'weekly', i % 10 from generate_series(0, 99) i`,
    `insert into buzz_audit_log ("actorId", action, "targetType", "targetId", "targetLabel", before, after, at)
     select md5('u' || (i % 12))::uuid::text, 'action.' || (i % 14), case when i % 3 = 0 then 'event' else 'member' end,
            md5('u' || (i % 3000))::uuid::text, 'Member ' || i, jsonb_build_object('role', 'MEMBER'), jsonb_build_object('role', 'ADMIN'),
            now() - i * interval '45 minutes'
     from generate_series(0, 19999) i`,
    `insert into buzz_election (id, year, title, phase, "createdById", "opensAt", "closesAt", "rollFrozenAt")
     select ${ID("el")}, (2022 + i) || '-' || (2023 + i), 'Board election ' || i,
            case when i < 4 then 'published' else 'voting' end, md5('u1')::uuid::text,
            now() - (5 - i) * interval '365 days', now() - (5 - i) * interval '365 days' + interval '14 days',
            now() - (5 - i) * interval '365 days'
     from generate_series(0, 4) i`,
    `insert into buzz_election_position (id, "electionId", title, "sortOrder")
     select md5('p' || i)::uuid::text, md5('el' || i / 8)::uuid::text, 'Position ' || i % 8, i % 8
     from generate_series(0, 39) i`,
    `insert into buzz_election_candidate (id, "positionId", "userId", statement, status)
     select md5('c' || i)::uuid::text, md5('p' || i / 3)::uuid::text, md5('u' || ((i * 29) % 3000))::uuid::text, 'Statement', 'approved'
     from generate_series(0, 119) i`,
    `insert into buzz_election_roll ("electionId", "userId")
     select md5('el' || e)::uuid::text, md5('u' || ((j * 7 + e * 131) % 3000))::uuid::text
     from generate_series(0, 4) e, generate_series(0, 399) j`,
    `insert into buzz_election_voter ("electionId", "positionId", "voterId")
     select md5('el' || e)::uuid::text, md5('p' || (e * 8 + p))::uuid::text, md5('u' || ((j * 7 + e * 131) % 3000))::uuid::text
     from generate_series(0, 4) e, generate_series(0, 7) p, generate_series(0, 239) j`,
    `insert into buzz_election_ballot ("positionId", "candidateId")
     select md5('p' || (e * 8 + p))::uuid::text, md5('c' || ((e * 8 + p) * 3 + j % 3))::uuid::text
     from generate_series(0, 4) e, generate_series(0, 7) p, generate_series(0, 239) j`,
    `insert into buzz_committee_cycle (id, "closesAt", "createdById")
     select 'cycle-' || i, now() - (8 - i) * interval '180 days', md5('u1')::uuid::text from generate_series(0, 7) i`,
    `insert into buzz_committee_application ("userId", cycle, "discordHandle", "wantsEvents")
     select ${ID("u")}, 'cycle-' || i % 8, 'handle' || i, true from generate_series(0, 299) i`,
    `insert into buzz_kin_group (id, year, semester, name, capacity)
     select md5('g' || i)::uuid::text, '2024-2025', 'sem-' || i / 10, 'Group ' || i, 12 from generate_series(0, 59) i`,
    `insert into buzz_kin_membership ("userId", semester, "groupId", points)
     select md5('u' || (i * 5 % 3000))::uuid::text, 'sem-' || i / 100, md5('g' || (i / 100 * 10 + i % 10))::uuid::text, i % 40
     from generate_series(0, 599) i`,
    `insert into buzz_mentorship_enrollment ("userId", role, year, status)
     select md5('u' || (i % 200 * 13))::uuid::text, case when i % 3 = 0 then 'mentor' else 'mentee' end,
            (2022 + i / 200) || '-' || (2023 + i / 200), 'enrolled'
     from generate_series(0, 599) i`,
    `insert into buzz_member_profile ("userId", "graduationYear") select ${ID("u")}, 2026 + i % 4 from generate_series(0, 1499) i`,
    `insert into buzz_leaderboard_preference ("userId", "hideName") select ${ID("u")}, i % 2 = 0 from generate_series(0, 99) i`,
    `insert into buzz_notification_preference ("userId", "eventEmails", "electionEmails")
     select ${ID("u")}, i % 5 <> 0, i % 7 <> 0 from generate_series(0, 299) i`,
    `insert into buzz_page (id, slug, title, published) select ${ID("pg")}, 'page-' || i, 'Page ' || i, i % 4 <> 0 from generate_series(0, 39) i`,
    `insert into buzz_page (slug, title, published) values ('site-banner', 'Banner', true)`,
    `insert into buzz_page_version ("pageId", number, slug, title, body, "publishedAt", "supersededAt")
     select md5('pg' || p)::uuid::text, n, 'page-' || p, 'Page ' || p, repeat('Body. ', 300),
            case when n < 10 or p % 2 = 1 then now() end, case when n < 10 then now() end
     from generate_series(0, 39) p, generate_series(1, 10) n`,
    `insert into buzz_page_redirect ("fromSlug", "pageId") select 'old-' || i, md5('pg' || i)::uuid::text from generate_series(0, 19) i`,
    `insert into buzz_page_image ("contentType", "byteSize", width, height, bytes, etag) select 'image/webp', 4000, 800, 600, repeat('A', 4000), md5('i' || i) from generate_series(0, 49) i`,
    `insert into buzz_board_photo ("userId", "contentType", "byteSize", bytes, etag) select ${ID("u")}, 'image/webp', 4000, repeat('A', 4000), md5('b' || i) from generate_series(0, 19) i`,
    `insert into buzz_resume ("userId", "fileName", "mimeType", "byteSize", "fileBytes") select ${ID("u")}, 'cv.pdf', 'application/pdf', 10000, repeat('A', 10000) from generate_series(0, 299) i`,
    `insert into buzz_rate_limit (key, "windowStart", count)
     select 'checkin:' || md5('u' || i % 500), date_trunc('minute', now()) - (i / 500) * interval '1 minute', 1 from generate_series(0, 4999) i`,
  ];
  for (const step of steps) await sql.unsafe(step);
  // vacuum, as autovacuum has by the time a table is this size: it sets the
  // visibility map, which the planner needs to choose an index-only scan.
  await sql.unsafe("vacuum (analyze)");
}

// ---- the queries ----

const root = new URL("..", import.meta.url).pathname;
const queries = [];

const goDir = `${root}sites/backend/internal/db/buzz/`;
for (const file of readdirSync(goDir).filter((f) => f.endsWith(".sql.go"))) {
  for (const m of readFileSync(goDir + file, "utf8").matchAll(
    /const \w+ = `-- name: (\w+) :\w+\n([^`]*)`/g,
  )) {
    queries.push({
      name: m[1],
      source: file.replace(".sql.go", ".sql"),
      text: m[2],
    });
  }
}

// The audit lists build their WHERE in Go: these are the shapes the page asks for,
// with the ORDER BY the Go has (the SELECT lists are copies).
const [logOrder, ledgerOrder] = [
  ...readFileSync(
    `${root}sites/backend/internal/rpc/audit/audit.go`,
    "utf8",
  ).matchAll(/` (ORDER BY [^`]*)`/g),
].map((m) => m[1]);
const log = `SELECT a.id, a.at, a.action, a."actorId", actor.name, actor.email, a."targetType", a."targetId", a."targetLabel", target.name, target.email, a.before, a.after
FROM buzz_audit_log a LEFT JOIN buzz_user actor ON actor.id = a."actorId"
LEFT JOIN buzz_user target ON a."targetType" = 'member' AND target.id = a."targetId"`;
const ledger = `SELECT l.id, l.at, l.delta, l.reason, l.source, l."eventId", u.id, u.name, u.email, actor.name, actor.email
FROM buzz_points_ledger l JOIN buzz_user u ON u.id = l."userId" LEFT JOIN buzz_user actor ON actor.id = l."actedByUserId"`;
for (const [name, where, n] of [
  ["AuditLog", "", 0],
  ["AuditLog+actor", ` WHERE a."actorId" = $1`, 1],
  [
    "AuditLog+action+window",
    ` WHERE a.action = $1 AND a.at >= $2 AND a.at < $3`,
    3,
  ],
]) {
  const page = ` ${logOrder} LIMIT $${n + 1} OFFSET $${n + 2}`;
  queries.push({
    name: name + " list",
    source: "audit.go",
    text: log + where + page,
  });
  queries.push({
    name: name + " count",
    source: "audit.go",
    text: `SELECT count(*)::int FROM buzz_audit_log a${where}`,
  });
}
for (const [name, where, n] of [
  ["Ledger", "", 0],
  ["Ledger+search", ` WHERE (u.name ILIKE $1 OR u.email ILIKE $1)`, 1],
  [
    "Ledger+source+window",
    ` WHERE l.source = $1 AND l.at >= $2 AND l.at < $3`,
    3,
  ],
]) {
  const page = ` ${ledgerOrder} LIMIT $${n + 1} OFFSET $${n + 2}`;
  queries.push({
    name: name + " list",
    source: "audit.go",
    text: ledger + where + page,
  });
  queries.push({
    name: name + " totals",
    source: "audit.go",
    text: `SELECT count(*)::int, coalesce(sum(l.delta), 0)::int FROM buzz_points_ledger l JOIN buzz_user u ON u.id = l."userId"${where}`,
  });
}

// The web's loaders: every `pool.query(` template literal in sites/web/src/data.
const dataDir = `${root}sites/web/src/data/`;
for (const file of readdirSync(dataDir).filter((f) => f.endsWith(".ts"))) {
  const src = readFileSync(dataDir + file, "utf8");
  const columns = /const COLUMNS = `([^`]*)`/.exec(src)?.[1] ?? "";
  let n = 0;
  for (const m of src.matchAll(/pool\.query(?:<[^`]*?>)?\(\s*`([^`]*)`/gs)) {
    queries.push({
      name: `web ${file.replace(".ts", "")} #${++n}`,
      source: file,
      text: m[1].replace("${COLUMNS}", columns),
    });
  }
}

// ---- the sweep ----

if (flag("--seed")) await seed();

const stats = new Map(
  (
    await sql`select relname, reltuples::bigint as n from pg_class where relkind = 'r' and relnamespace = 'public'::regnamespace`
  ).map((r) => [r.relname, Number(r.n)]),
);
const firstColumn = new Map(
  (
    await sql`select indexname, indexdef from pg_indexes where schemaname = 'public'`
  ).map((r) => [
    r.indexname,
    /\(\s*"?([\w]+|lower)/.exec(
      r.indexdef.slice(r.indexdef.indexOf("("), r.indexdef.indexOf("(") + 80),
    )?.[1],
  ]),
);

// What one plan does that a seeded volume makes expensive.
function findings(plan) {
  const out = [];
  const lines = plan.split("\n");
  lines.forEach((line, i) => {
    const seq = /Seq Scan on (\w+)/.exec(line);
    if (seq && (stats.get(seq[1]) ?? 0) > BIG)
      out.push(`SEQ SCAN ${seq[1]} (${stats.get(seq[1])} rows)`);
    const sort = /^\s*(?:->\s*)?Sort .*rows=(\d+)/.exec(line); // an Incremental Sort reads presorted rows
    if (sort && Number(sort[1]) > BIG) out.push(`SORT ${sort[1]} rows`);
    const idx =
      /Index (?:Only )?Scan(?: Backward)? using "?(\w+)"? on (\w+)/.exec(line);
    if (idx && (stats.get(idx[2]) ?? 0) > BIG) {
      const cond = /^\s*Index Cond: (.*)$/.exec(
        lines.slice(i + 1, i + 4).find((l) => l.includes("Index Cond:")) ?? "",
      )?.[1];
      const lead = firstColumn.get(idx[1]);
      if (cond && lead && lead !== "lower" && !cond.includes(lead))
        out.push(
          `INDEX ${idx[1]} filtered on a later column only (${cond.slice(0, 60)})`,
        );
    }
  });
  return [...new Set(out)];
}

// Parameter values: by type, unless VALUES names the query. A text parameter is
// a member id, which any id column plans the same as a real one (no most common
// values among uuids); a low-cardinality column (a phase, a semester) is named
// in VALUES. Literals, in parameter order.
const uid = `'${id("u", 1500)}'`; // a column too short for it (varchar(9)) gets 'a'
const event = `'${id("e", 100)}'`; // 60 check-ins, past, live
const election = `'${id("el", 4)}'`; // the latest: 5 x 240 voters, 400 on the roll
const VALUES = {
  ElectionVotedPositions: [uid, `'2026-2027'`],
  ElectionYearTally: [`'2026-2027'`],
  ElectionTree: [`'2026-2027'`],
  ElectionRollSizes: [`'2026-2027'`],
  EventUserByEmail: [`'member1500@gatech.edu'`],
  // top_n, viewer, row_limit, from_at, to_at
  Leaderboard: ["50", uid, "100", `now() - interval '365 days'`, "now()"],
  EventRoster: [event, "50", "0"],
  EventExportRows: [event, "50"],
  ElectionFreezeRoll: [
    election,
    `now() - interval '365 days'`,
    "now()",
    "100000",
  ], // no one qualifies: times the scan, not the inserts
  Roster: ["null", `'points'`, "0", "50"], // pattern, sort, offset, limit
};
function literal(type, i, window, name, text) {
  if (VALUES[name]) return VALUES[name][i];
  if (type === "integer[]") return "array[0, 1]";
  if (type.endsWith("[]")) return `array[${text}, ${text}]::${type}`;
  if (type.startsWith("timestamp"))
    return window.has(i) ? `now() - interval '365 days'` : "now()";
  if (type === "integer" || type === "bigint" || type === "smallint")
    return "50"; // a LIMIT or an OFFSET, a count; VALUES names the few that differ
  if (type === "boolean") return "true";
  if (type === "uuid") return "gen_random_uuid()";
  if (type === "jsonb") return "'{}'::jsonb";
  return type.startsWith("text") || type.startsWith("character")
    ? text
    : "null";
}

const only = flag("--only") ? value("--only").toLowerCase() : "";
const conn = await sql.reserve();
await conn.unsafe("set plan_cache_mode = force_custom_plan");
const plans = [];
const flagged = [];
let planned = 0;
for (const q of queries.filter((q) => q.name.toLowerCase().includes(only))) {
  try {
    await conn.unsafe(`prepare p as ${q.text}`);
    const types = (
      await conn.unsafe(
        "select parameter_types from pg_prepared_statements where name = 'p'",
      )
    )[0].parameter_types;
    // With two instants, the one compared with >= opens a year's window and the other closes it.
    const stamps = types.flatMap((t, i) =>
      t.startsWith("timestamp") ? [i] : [],
    );
    const window = new Set(
      stamps.length < 2
        ? []
        : stamps.filter((i) =>
            new RegExp(`>=?\\s*\\$${i + 1}\\b`).test(q.text),
          ),
    );
    let call = "";
    const explain = async (options) =>
      (await conn.unsafe(`explain (${options}) execute ${call}`))
        .map((r) => r["QUERY PLAN"])
        .join("\n");
    let text;
    for (const value of [uid, "'a'"]) {
      call =
        types.length === 0
          ? "p"
          : `p(${types.map((t, i) => literal(t, i, window, q.name, value)).join(", ")})`;
      try {
        text = await explain("costs on");
        break;
      } catch (e) {
        if (value === "'a'" || !/too long/.test(e.message)) throw e;
      }
    }
    planned++;
    plans.push(`### ${q.name} (${q.source})\n${text}`);
    const found = findings(text);
    if (found.length === 0) continue;
    flagged.push(q.name);
    let line = `${q.name.padEnd(40)} ${found.join("; ")}`;
    if (flag("--time")) {
      const ms = [];
      for (let i = 0; i < 7; i++) {
        await conn.unsafe("begin");
        const run = await explain("analyze, costs off");
        await conn.unsafe("rollback");
        ms.push(Number(/Execution Time: ([\d.]+)/.exec(run)[1]));
      }
      ms.sort((a, b) => a - b);
      line += `\n${" ".repeat(41)}${ms[3].toFixed(2)} ms median (min ${ms[0].toFixed(2)}, max ${ms[6].toFixed(2)}, 7 runs)`;
    }
    console.log(line);
  } catch (e) {
    plans.push(`### ${q.name}\nERROR ${e.message}`);
    console.log(`${q.name.padEnd(40)} plan error: ${e.message}`);
    await conn.unsafe("rollback").catch(() => {});
  } finally {
    await conn.unsafe("deallocate all").catch(() => {});
  }
}
console.log(
  `\n${planned} queries planned, ${flagged.length} flagged. Tables over ${BIG} rows:`,
);
console.log(
  [...stats]
    .filter(([, n]) => n > BIG)
    .map(([t, n]) => `${t}=${n}`)
    .join(" "),
);
if (flag("--plans")) writeFileSync(value("--plans"), plans.join("\n\n") + "\n");
conn.release();
await sql.close();
