import { describe, expect, it } from "bun:test";
import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import path from "node:path";

import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { StdioClientTransport } from "@modelcontextprotocol/sdk/client/stdio.js";

import { appBuild } from "../../sites/web/build-version";

const root = path.resolve(import.meta.dirname, "../..");

describe("buzz mcp server over stdio", () => {
  it("lists tools and answers read-only calls", async () => {
    const env: Record<string, string> = {};
    for (const [k, v] of Object.entries(process.env)) {
      // The refusal check below needs no scratch DB in the server's env.
      if (
        v !== undefined &&
        ![
          "DATABASE_URL",
          "TEST_DATABASE_URL",
          "CONCURRENCY_DATABASE_URL",
        ].includes(k)
      ) {
        env[k] = v;
      }
    }
    // Shallow clones (GitHub CI): server returns MAJOR.MINOR.0 instead of the computed build.
    const webDir = path.join(root, "sites/web");
    const shallow = execFileSync(
      "git",
      ["rev-parse", "--is-shallow-repository"],
      {
        cwd: webDir,
        encoding: "utf8",
      },
    ).trim();
    let expected: string;
    if (shallow === "true") {
      const pkg = JSON.parse(
        readFileSync(path.join(webDir, "package.json"), "utf8"),
      ) as { version: string };
      const [major, minor] = pkg.version.split(".");
      expected = `${major}.${minor}.0`;
    } else {
      expected = appBuild().version;
    }
    const client = new Client({ name: "test", version: "0.0.0" });
    await client.connect(
      new StdioClientTransport({
        command: "bun",
        args: ["packages/mcp/src/index.ts"],
        cwd: root,
        env,
      }),
    );
    try {
      const serverVersion = client.getServerVersion()?.version;
      expect(serverVersion).toMatch(/^\d+\.\d+\.\d+$/);
      expect(serverVersion).toBe(expected);

      const { tools } = await client.listTools();
      expect(tools.map((t) => t.name).sort()).toEqual([
        "buzz_check",
        "buzz_find",
        "buzz_status",
      ]);

      const text = async (name: string, args: Record<string, unknown> = {}) => {
        const r = await client.callTool({ name, arguments: args });
        expect(r.isError).toBeFalsy();
        return JSON.stringify(r.content);
      };
      expect(await text("buzz_find", { q: "page.create" })).toContain(
        "packages/api/src/routers/page.ts:",
      );
      expect(
        await text("buzz_find", {
          q: "bot/00001_baseline.sql",
          in: "migration",
        }),
      ).toContain("sites/backend/db/migrations/bot/00001_baseline.sql");
      expect(
        await text("buzz_find", { q: "discord_bot.events", in: "table" }),
      ).toContain("table discord_bot.events");
      expect(
        await text("buzz_find", { q: "buzz_page", in: "table" }),
      ).toContain("slug  varchar(60)");
      expect(
        await text("buzz_find", { q: "cron/discord", in: "route" }),
      ).toContain("/api/cron/discord-reminders  api");
      expect(await text("buzz_find", { q: "/event", in: "cmd" })).toContain(
        "(subcommand)",
      );

      // AGENTS.md is a resource now, not a tool.
      const guide = await client.readResource({ uri: "buzz://AGENTS.md" });
      expect(JSON.stringify(guide.contents)).toContain("## MCP server");

      // The bot tasks are guarded: without a scratch DB the call is refused.
      const refused = await client.callTool({
        name: "buzz_check",
        arguments: { tasks: ["bot:test:db:concurrency"] },
      });
      expect(refused.isError).toBe(true);
      expect(JSON.stringify(refused.content)).toContain("Refused");
    } finally {
      await client.close();
    }
  }, 30_000);
});
