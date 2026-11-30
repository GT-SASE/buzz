import { is } from "drizzle-orm";
import { getTableConfig, PgTable } from "drizzle-orm/pg-core";

import { readRepoFile } from "./repo";

const SCHEMA_FILE = "packages/db/src/schema.ts";

/**
 * The buzz Drizzle tables, each with its columns, keys and indexes. Imports the
 * schema file directly, not the `@buzz/db` index, because the index opens a
 * database client.
 */
export async function buzzTables(): Promise<
  { name: string; detail: string }[]
> {
  const schema = (await import("@buzz/db/schema")) as Record<string, unknown>;
  const source = readRepoFile(SCHEMA_FILE).split(/\r?\n/);

  const tables: { name: string; detail: string }[] = [];
  for (const [exportName, value] of Object.entries(schema)) {
    if (!is(value, PgTable)) continue;
    const cfg = getTableConfig(value);
    const line =
      source.findIndex((l) => l.startsWith(`export const ${exportName} =`)) + 1;
    const lines = [`${cfg.name}  (${exportName}, ${SCHEMA_FILE}:${line})`];
    for (const c of cfg.columns) {
      const flags = [
        c.primary ? "primary" : "",
        c.notNull ? "notNull" : "",
        c.hasDefault ? "default" : "",
      ].filter(Boolean);
      lines.push(
        `  ${c.name}  ${c.getSQLType()}${flags.length ? `  ${flags.join(" ")}` : ""}`,
      );
    }
    for (const pk of cfg.primaryKeys) {
      lines.push(`  PK (${pk.columns.map((c) => c.name).join(", ")})`);
    }
    for (const fk of cfg.foreignKeys) {
      const r = fk.reference();
      const rules = (["onDelete", "onUpdate"] as const)
        .filter((k) => fk[k] && fk[k] !== "no action")
        .map((k) => `${k}=${fk[k]}`);
      lines.push(
        `  FK (${r.columns.map((c) => c.name).join(", ")}) -> ${getTableConfig(r.foreignTable).name}(${r.foreignColumns.map((c) => c.name).join(", ")})${rules.length ? ` ${rules.join(" ")}` : ""}`,
      );
    }
    for (const u of cfg.uniqueConstraints) {
      lines.push(`  UNIQUE (${u.columns.map((c) => c.name).join(", ")})`);
    }
    for (const i of cfg.indexes) {
      const ic = i.config;
      const cols = ic.columns
        .map((c) => ("name" in c ? c.name : "<expr>"))
        .join(", ");
      lines.push(`  ${ic.unique ? "UNIQUE " : ""}INDEX ${ic.name}: (${cols})`);
    }
    for (const ck of cfg.checks) lines.push(`  CHECK ${ck.name}`);
    tables.push({ name: cfg.name, detail: lines.join("\n") });
  }
  return tables.sort((a, b) => a.name.localeCompare(b.name));
}
