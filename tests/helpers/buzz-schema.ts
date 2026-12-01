import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const MIGRATIONS = join(
  import.meta.dirname,
  "..",
  "..",
  "sites",
  "backend",
  "db",
  "migrations",
  "buzz",
);

/**
 * buzz's tables as the goose migrations make them: the Up section of each file in
 * name order, which is plain SQL (goose's directives are comments), so a fresh database
 * can run it with no migration tool.
 */
export function buzzSchemaSql(): string {
  return readdirSync(MIGRATIONS)
    .filter((name) => name.endsWith(".sql"))
    .sort()
    .map((name) => {
      const file = readFileSync(join(MIGRATIONS, name), "utf8");
      const down = file.indexOf("\n-- +goose Down");
      return down === -1 ? file : `${file.slice(0, down)}\n`;
    })
    .join("");
}
