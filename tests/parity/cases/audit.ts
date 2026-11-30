import type { SQL } from "bun";

import type { Case } from "../harness";
import { at, DAY, HOUR } from "./clock";

/**
 * `audit.log`, `audit.actors` and `audit.ledger` from P8. Every procedure is a
 * query: all of them are `readOnly`. The rows carry explicit instants, so
 * neither side reads the clock.
 */

// The fixed callers are users "parity-<who>" (see harness.ts).
const OFFICER = "parity-officer";
const BOSS = "parity-superAdmin";

/** One audit row; `before` and `after` are JSON text. */
const audit = (
  id: string,
  actor: string,
  action: string,
  targetType: string,
  targetId: string | null,
  label: string | null,
  ago: number,
  before: string | null = null,
  after: string | null = null,
) =>
  `('${id}', '${actor}', '${action}', '${targetType}', ${targetId ? `'${targetId}'` : "null"}, ${label ? `'${label}'` : "null"}, ${before ? `'${before}'::jsonb` : "null"}, ${after ? `'${after}'::jsonb` : "null"}, '${at(-ago)}')`;

const ledger = (
  id: string,
  user: string,
  delta: number,
  source: string,
  ago: number,
  event: string | null = null,
  by: string | null = null,
  reason = "parity",
) =>
  `('${id}', '${user}', ${delta}, '${reason}', '${source}', ${event ? `'${event}'` : "null"}, ${by ? `'${by}'` : "null"}, '${at(-ago)}')`;

async function seedAudit(sql: SQL) {
  await sql.unsafe(`
    insert into public.buzz_user (id, name, email, role) values
      ('ada', 'Ada Lovelace', 'ada@parity.test', 'MEMBER'),
      ('noname', null, 'noname@parity.test', 'MEMBER');
    insert into public.buzz_audit_log (id, "actorId", action, "targetType", "targetId", "targetLabel", before, after, at) values
      ${[
        audit(
          "a1",
          OFFICER,
          "member.set_role",
          "member",
          "ada",
          "ada@parity.test",
          10 * DAY,
          `{"role":"MEMBER"}`,
          `{"role":"ADMIN","reason":"it''s her turn"}`,
        ),
        audit(
          "a2",
          BOSS,
          "member.set_role",
          "member",
          "noname",
          "noname@parity.test",
          9 * DAY,
          '{"role":"ADMIN"}',
          '{"role":"MEMBER"}',
        ),
        audit(
          "a3",
          OFFICER,
          "event.create",
          "event",
          "an-event",
          "Kickoff",
          8 * DAY,
          null,
          '{"title":"Kickoff","points":10,"nested":{"k":[1,"a",null]}}',
        ),
        audit(
          "a4",
          OFFICER,
          "export.roster",
          "roster",
          null,
          "Whole roster",
          7 * DAY,
          null,
          '{"rows":3}',
        ),
        // The same instant as a6: the id breaks the tie.
        audit(
          "a5",
          "ghost",
          "member.set_role",
          "member",
          "gone-member",
          "gone@parity.test",
          6 * DAY,
          '{"role":"MEMBER"}',
          '{"role":"ADMIN"}',
        ),
        audit(
          "a6",
          OFFICER,
          "event.update",
          "event",
          "an-event",
          "Kickoff",
          6 * DAY,
        ),
        audit(
          "a7",
          BOSS,
          "resume.download",
          "member",
          "ada",
          "ada@parity.test",
          2 * DAY,
          null,
          '{"bytes":1}',
        ),
        audit("a8", OFFICER, "page.publish", "page", "a-page", "About", HOUR),
      ].join(", ")};
  `);
}

async function seedLedger(sql: SQL) {
  await sql.unsafe(`
    insert into public.buzz_user (id, name, email, role) values
      ('ada', 'Ada Lovelace', 'ada@parity.test', 'MEMBER'),
      ('noname', null, 'noname@parity.test', 'MEMBER'),
      ('pct', '100% sure', 'pct@parity.test', 'MEMBER'),
      ('under', 'a_b', 'weird@parity.test', 'MEMBER');
    insert into public.buzz_event (id, title, "startsAt", "checkInCode", "createdById")
      values ('an-event', 'Kickoff', '${at(-20 * DAY)}', 'ABCD2345', '${OFFICER}');
    insert into public.buzz_points_ledger (id, "userId", delta, reason, source, "eventId", "actedByUserId", at) values
      ${[
        ledger("l1", "ada", 10, "check_in", 20 * DAY, "an-event"),
        ledger(
          "l2",
          "ada",
          5,
          "manual_check_in",
          19 * DAY,
          "an-event",
          OFFICER,
          "Forgot to scan",
        ),
        ledger(
          "l3",
          "ada",
          -10,
          "check_in_removed",
          18 * DAY,
          "an-event",
          OFFICER,
        ),
        ledger("l4", "noname", 25, "opening_balance", 17 * DAY),
        ledger(
          "l5",
          "parity-member",
          3,
          "kin_award",
          5 * DAY,
          null,
          BOSS,
          "Mentoring",
        ),
        ledger("l6", "under", 7, "kin_group_award", 5 * DAY, null, OFFICER),
        ledger("l7", "pct", 1, "check_in", 2 * DAY, "an-event"),
      ].join(", ")};
  `);
}

const query = (path: string, name: string, rest: Partial<Case> = {}): Case => ({
  name: `${path}: ${name}`,
  path,
  as: "officer",
  readOnly: true,
  ...rest,
});

const refused = (path: string): Case[] => [
  query(path, "a member is refused", { as: "member", input: {} }),
  query(path, "no session cookie is refused", { as: "anonymous", input: {} }),
];

const log = (name: string, input: unknown): Case =>
  query("audit.log", name, { seed: seedAudit, input });
const ledgerCase = (name: string, input: unknown): Case =>
  query("audit.ledger", name, { seed: seedLedger, input });

export const AUDIT_CASES: Case[] = [
  query("audit.log", "an empty log", { input: {} }),
  log("every row, newest first", {}),
  log("one actor", { actorId: OFFICER }),
  log("an actor with no account", { actorId: "ghost" }),
  log("one action", { action: "member.set_role" }),
  log("an actor and an action", { actorId: BOSS, action: "member.set_role" }),
  log("a window, from included and to left out", {
    from: new Date(at(-9 * DAY)),
    to: new Date(at(-6 * DAY)),
  }),
  log("a page", { limit: 3, offset: 2 }),
  log("past the last row", { limit: 5, offset: 20 }),
  log("no match", { actorId: "nobody" }),
  ...refused("audit.log"),
  query("audit.log", "a limit over 100 is refused", { input: { limit: 101 } }),
  // zod counts code points, so 255 emoji (510 UTF-16 units) fit and 256 do not.
  query("audit.log", "an actor of 255 emoji is allowed", {
    input: { actorId: "😀".repeat(255) },
  }),
  query("audit.log", "an actor of 256 emoji is refused", {
    input: { actorId: "😀".repeat(256) },
  }),
  query("audit.log", "an unknown action is refused", {
    input: { action: "member.teleport" },
  }),

  query("audit.actors", "an empty log"),
  query("audit.actors", "everyone who appears, by name, email or id", {
    seed: seedAudit,
  }),
  query("audit.actors", "a member is refused", { as: "member" }),
  query("audit.actors", "no session cookie is refused", { as: "anonymous" }),

  query("audit.ledger", "an empty ledger", { input: {} }),
  ledgerCase("every row, newest first", {}),
  ledgerCase("a member by name", { search: "ada" }),
  ledgerCase("a member by email, in another case", { search: "WEIRD@" }),
  ledgerCase("a member with no name, by email", { search: "noname" }),
  ledgerCase("% is a percent sign", { search: "%" }),
  ledgerCase("_ is an underscore", { search: "_" }),
  ledgerCase("a search is trimmed", { search: "  ada  " }),
  ledgerCase("a blank search is no search", { search: "   " }),
  ledgerCase("one source", { source: "check_in_removed" }),
  ledgerCase("a member and a source", { search: "ada", source: "check_in" }),
  ledgerCase("a window", {
    from: new Date(at(-19 * DAY)),
    to: new Date(at(-5 * DAY)),
  }),
  ledgerCase("a page", { limit: 2, offset: 1 }),
  ledgerCase("no match", { search: "nobody by this name" }),
  ...refused("audit.ledger"),
  query("audit.ledger", "a search of 100 emoji is allowed", {
    input: { search: "😀".repeat(100) },
  }),
  // zod trims first, then counts: padding does not count toward the 100.
  query("audit.ledger", "a search of 100 characters and padding is allowed", {
    input: { search: "  " + "x".repeat(100) + "  " },
  }),
  query("audit.ledger", "a search of 101 characters and padding is refused", {
    input: { search: "  " + "x".repeat(101) + "  " },
  }),
  query("audit.ledger", "a search of 101 emoji is refused", {
    input: { search: "😀".repeat(101) },
  }),
  query("audit.ledger", "a search over 100 characters is refused", {
    input: { search: "x".repeat(101) },
  }),
];
