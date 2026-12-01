import { describe, expect, it } from "bun:test";

import { botCommands, describeCommand } from "../../packages/mcp/src/bot";
import { botDbObjects } from "../../packages/mcp/src/bot-db";
import { find } from "../../packages/mcp/src/find";
import { listProcedures } from "../../packages/mcp/src/procedures";
import { listRoutes } from "../../packages/mcp/src/routes";
import { buzzTables } from "../../packages/mcp/src/schema";

describe("mcp introspection", () => {
  it("parses tRPC procedures", () => {
    const all = listProcedures();
    const create = all.find((p) => p.path === "page.create");
    expect(create).toMatchObject({ access: "admin", kind: "mutation" });
    expect(create?.line).toBeGreaterThan(0);
    expect(
      all.some((p) => p.access === "protected" && p.kind === "query"),
    ).toBe(true);
  });

  it("describes the pages table with its slug column", async () => {
    const page = (await buzzTables()).find((t) => t.name === "buzz_page");
    expect(page?.detail).toMatch(/\n {2}slug {2}varchar\(60\)/);
    expect(page?.detail).toContain("FK (createdById) -> buzz_user(id)");
  });

  it("lists routes with route groups stripped", () => {
    const routes = listRoutes();
    expect(routes.find((r) => r.url === "/portal/admin/pages")?.tag).toBe(
      "portal admin",
    );
    expect(routes.find((r) => r.url === "/[slug]")?.tag).toBe("marketing");
    expect(routes.some((r) => r.url.includes("("))).toBe(false);
  });
});

describe("mcp bot introspection", () => {
  it("applies the real bot migrations to PGlite and describes them", async () => {
    const objects = await botDbObjects();
    const detail = (name: string) =>
      objects.find((o) => o.name === name)?.detail ?? "";
    for (const t of ["events", "tasks", "event_steps"]) {
      expect(detail(`discord_bot.${t}`)).toStartWith(
        `table discord_bot.${t}\n`,
      );
    }
    // Columns, types, nullability and defaults come from the catalogs.
    expect(detail("discord_bot.events")).toMatch(
      /\n {2}guild_id {2}discord_bot\.discord_id {2}notNull/,
    );
    expect(detail("discord_bot.events")).toMatch(
      /\n {2}status {2}discord_bot\.event_status {2}notNull default 'active'/,
    );
    // Columns and enum values the bot's history added late, in sort order.
    expect(detail("discord_bot.event_steps")).toContain(
      "not_needed_at  timestamp with time zone",
    );
    expect(detail("discord_bot.event_step_kind")).toMatch(
      /^enum discord_bot\.event_step_kind: .*engage_picture, budget_approved, slides/,
    );
    expect(detail("discord_bot.discord_id")).toBe(
      "domain discord_bot.discord_id: text",
    );
    expect(detail("discord_bot.row_versions")).toStartWith("table ");
    expect(detail("discord_bot.event_steps")).toContain(
      "CONSTRAINT event_steps_pkey: PRIMARY KEY (event_id, kind)",
    );
    // The database holds no functions or triggers of the bot's; the writes are TypeScript.
    expect(objects.some((o) => o.detail.startsWith("function "))).toBe(false);
  }, 60_000);

  it("lists slash commands, subcommands and options", async () => {
    const event = (await botCommands()).find((c) => c.name === "event");
    const out = describeCommand(event!);
    expect(out).toStartWith("/event");
    expect(out).toMatch(/\n {2}create {2}\(subcommand\)/);
    expect(out).toMatch(/\n {4}name: string {2}required/);
  });
});

describe("find", () => {
  it("counts every kind with no arguments", async () => {
    expect(await find()).toMatch(
      /^rpc \d+ {2}table \d+ {2}route \d+ {2}cmd \d+ {2}migration \d+$/,
    );
  }, 60_000);

  it("lists one name a line, 50 a page, and says when there are more", async () => {
    const first = (await find(undefined, "rpc")).split("\n");
    expect(first).toHaveLength(51);
    expect(first[0]).toMatch(/^\S+ {2}\S+ (query|mutation)$/);
    expect(first.at(-1)).toBe("more: page=2");
    const last = await find(undefined, "rpc", 99);
    expect(last).toStartWith("no page 99");
    // The last page has no footer.
    const total = Number(/rpc (\d+)/.exec(await find())?.[1]);
    const lastPage = Math.ceil(total / 50);
    expect(await find(undefined, "rpc", lastPage)).not.toContain("more:");
  }, 60_000);

  it("returns the detail for an exact name or a single hit", async () => {
    expect(await find("page.create", "rpc")).toMatch(
      /^page\.create {2}admin mutation {2}packages\/api\/src\/routers\/page\.ts:\d+$/,
    );
    expect(await find("/portal/admin/pages", "route")).toContain(
      "portal admin  sites/web/src/app/",
    );
    expect(await find("buzz_page_redirect", "table")).toStartWith(
      "buzz_page_redirect  (",
    );
  });

  it("groups hits by kind when no kind is given, and reports none", async () => {
    const out = await find("page");
    expect(out).toStartWith("rpc:\npage.");
    expect(out).toContain("\ntable:\nbuzz_page");
    expect(out).toContain("\nroute:\n");
    expect(await find("zzz-none", "route")).toBe("no match");
  }, 60_000);
});
