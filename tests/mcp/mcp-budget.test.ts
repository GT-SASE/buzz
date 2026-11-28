import { describe, expect, it } from "bun:test";
import { readFileSync } from "node:fs";
import path from "node:path";

import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { InMemoryTransport } from "@modelcontextprotocol/sdk/inMemory.js";

import { CHECK_TASKS, failText, passText } from "../../packages/mcp/src/checks";
import { formatCiRun, formatMain } from "../../packages/mcp/src/project";
import {
  cap,
  createServer,
  MAX_RESPONSE_BYTES,
} from "../../packages/mcp/src/server";

const bytes = (s: string) => Buffer.byteLength(s, "utf8");

/** `item bytes` per line; `#` starts a comment. Items may contain spaces. */
function readBudget(): Map<string, number> {
  const file = path.resolve(
    import.meta.dirname,
    "../../packages/mcp/budget.txt",
  );
  const budget = new Map<string, number>();
  for (const raw of readFileSync(file, "utf8").split(/\r?\n/)) {
    const line = raw.trim();
    if (!line || line.startsWith("#")) continue;
    const m = /^(.*\S)\s+(\d+)$/.exec(line);
    if (!m) throw new Error(`budget.txt: cannot read "${line}"`);
    budget.set(m[1]!, Number(m[2]));
  }
  return budget;
}

/** Each call is measured as the text the agent reads; the lists as the JSON sent. */
const CALLS: [item: string, args: Record<string, unknown>][] = [
  ["find", {}],
  ["find in=rpc", { in: "rpc" }],
  ["find in=route", { in: "route" }],
  ["find in=table", { in: "table" }],
  ["find in=cmd", { in: "cmd" }],
  ["find in=migration", { in: "migration" }],
  ["find q=page.create in=rpc", { q: "page.create", in: "rpc" }],
  ["find q=buzz_page in=table", { q: "buzz_page", in: "table" }],
  [
    "find q=discord_bot.events in=table",
    { q: "discord_bot.events", in: "table" },
  ],
  ["find q=/event in=cmd", { q: "/event", in: "cmd" }],
];

describe("mcp budget", () => {
  it("keeps tools/list and every typical response under budget.txt", async () => {
    const server = createServer("0.0.0");
    const client = new Client({ name: "budget", version: "0.0.0" });
    const [a, b] = InMemoryTransport.createLinkedPair();
    await Promise.all([server.connect(a), client.connect(b)]);

    const measured = new Map<string, number>();
    try {
      const list = await client.listTools();
      measured.set("tools/list", bytes(JSON.stringify(list)));
      measured.set(
        "resources/list",
        bytes(JSON.stringify(await client.listResources())),
      );
      for (const tool of list.tools) {
        expect(tool.description?.length).toBeLessThanOrEqual(100);
        const props = (tool.inputSchema.properties ?? {}) as Record<
          string,
          { description?: string }
        >;
        for (const p of Object.values(props)) {
          expect(p.description?.length ?? 0).toBeLessThanOrEqual(30);
        }
      }

      for (const [item, args] of CALLS) {
        const r = (await client.callTool({
          name: "buzz_find",
          arguments: args,
        })) as { content: { text: string }[]; isError?: boolean };
        expect(r.isError).toBeFalsy();
        const text = r.content.map((c) => c.text).join("");
        expect(bytes(text)).toBeLessThanOrEqual(MAX_RESPONSE_BYTES);
        measured.set(item, bytes(text));
      }
    } finally {
      await client.close();
    }

    // check and status call out to turbo, gh and the live site, so they are
    // measured at their longest from the formatters that build them.
    const noisy = Array.from(
      { length: 80 },
      (_, i) => `(fail) ${i} error TS2322: ${"x".repeat(300)}`,
    ).join("\n");
    measured.set("check PASS", bytes(passText([...CHECK_TASKS], 612.3)));
    measured.set("check FAIL", bytes(failText([...CHECK_TASKS], noisy)));
    const longSha = "a".repeat(40);
    const failedRun = {
      conclusion: "failure",
      status: "completed",
      headSha: "b".repeat(40),
      url: "https://github.com/GT-SASE/buzz/actions/runs/12345678901",
    };
    measured.set(
      "status main line",
      bytes(
        formatMain(
          longSha,
          "x".repeat(72),
          [
            {
              context: "Vercel",
              state: "failure",
              description: "d".repeat(99),
            },
          ],
          formatCiRun([failedRun], longSha),
        ),
      ),
    );

    const budget = readBudget();
    const over = [...measured]
      .filter(([item, n]) => n > (budget.get(item) ?? 0))
      .map(
        ([item, n]) => `${item}: ${n} B, budget ${budget.get(item) ?? "none"}`,
      );
    expect(over).toEqual([]);
    expect([...budget.keys()].filter((k) => !measured.has(k))).toEqual([]);
  }, 60_000);

  it("cuts a response at MAX_RESPONSE_BYTES on a line break", () => {
    const long = Array.from({ length: 2000 }, (_, i) => `line ${i}`).join("\n");
    const out = cap(long);
    expect(bytes(out)).toBeLessThanOrEqual(MAX_RESPONSE_BYTES);
    expect(out).toEndWith("\n... cut; narrow q or in");
    expect(cap("short")).toBe("short");
  });
});
