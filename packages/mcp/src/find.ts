import { BOT_MIGRATIONS_DIR, botCommands, describeCommand } from "./bot";
import { botDbObjects } from "./bot-db";
import { listProcedures } from "./procedures";
import { listDir } from "./repo";
import { listRoutes } from "./routes";
import { buzzTables } from "./schema";

export const KINDS = ["rpc", "table", "route", "cmd", "migration"] as const;
export type Kind = (typeof KINDS)[number];

const PAGE_SIZE = 50;
const MIGRATIONS_DIR = "sites/backend/db/migrations/buzz";

/** `line` is the one-line listing; `detail` is what an exact name returns. */
type Entry = { name: string; line: string; detail: string };

const sqlFiles = (dir: string) =>
  listDir(dir).filter((f) => f.endsWith(".sql"));

const LOADERS: Record<Kind, () => Entry[] | Promise<Entry[]>> = {
  rpc: () =>
    listProcedures().map((p) => ({
      name: p.path,
      line: `${p.path}  ${p.access} ${p.kind}`,
      detail: `${p.path}  ${p.access} ${p.kind}  ${p.file}:${p.line}`,
    })),
  route: () =>
    listRoutes().map((r) => ({
      name: r.url,
      line: `${r.url}  ${r.tag}`,
      detail: `${r.url}  ${r.tag}  ${r.file}`,
    })),
  cmd: async () =>
    (await botCommands()).map((c) => ({
      name: `/${c.name}`,
      line: `/${c.name}  ${c.description ?? ""}`.trimEnd(),
      detail: describeCommand(c),
    })),
  table: async () => [
    ...(await buzzTables()).map((t) => ({ ...t, line: t.name })),
    ...(await botDbObjects()).map((o) => ({
      ...o,
      line: o.detail.split("\n", 1)[0] ?? o.name,
    })),
  ],
  migration: () => [
    ...sqlFiles(MIGRATIONS_DIR).map((f) => ({
      name: f,
      line: f,
      detail: `${MIGRATIONS_DIR}/${f}`,
    })),
    ...sqlFiles(BOT_MIGRATIONS_DIR).map((f) => ({
      name: `bot/${f}`,
      line: `bot/${f}`,
      detail: `${BOT_MIGRATIONS_DIR}/${f}`,
    })),
  ],
};

/**
 * No `q` and no `in`: a count per kind. Otherwise the entries of `in` (all
 * kinds when unset) whose name contains `q`, 50 a page. An exact name, or a
 * single hit, returns its detail instead of a list. Only the kinds searched
 * are loaded, so `in` also skips booting PGlite for the bot's tables.
 */
export async function find(q?: string, kind?: Kind, page = 1): Promise<string> {
  const needle = q?.trim().toLowerCase();
  const loaded = await Promise.all(
    (kind ? [kind] : KINDS).map(async (k) => [k, await LOADERS[k]()] as const),
  );
  if (!needle && !kind) {
    return loaded.map(([k, entries]) => `${k} ${entries.length}`).join("  ");
  }
  const hits = loaded.flatMap(([k, entries]) =>
    entries
      .filter((e) => !needle || e.name.toLowerCase().includes(needle))
      .map((entry) => ({ k, entry })),
  );
  if (hits.length === 0) return "no match";

  const exact = hits.filter((h) => h.entry.name.toLowerCase() === needle);
  const detail = exact.length > 0 ? exact : hits.length === 1 ? hits : [];
  if (detail.length > 0) return detail.map((h) => h.entry.detail).join("\n\n");

  const start = (page - 1) * PAGE_SIZE;
  const shown = hits.slice(start, start + PAGE_SIZE);
  if (shown.length === 0) return `no page ${page}; ${hits.length} hits`;
  const lines: string[] = [];
  let last: Kind | undefined;
  for (const { k, entry } of shown) {
    if (!kind && k !== last) lines.push(`${k}:`);
    last = k;
    lines.push(entry.line);
  }
  if (start + PAGE_SIZE < hits.length) lines.push(`more: page=${page + 1}`);
  return lines.join("\n");
}
