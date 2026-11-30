import { McpServer } from "@modelcontextprotocol/sdk/server/mcp.js";
import { z } from "zod";

import { CHECK_TASKS, runChecks } from "./checks";
import { find, KINDS } from "./find";
import { status } from "./project";
import { readRepoFile } from "./repo";

/** No response goes over this many bytes. */
export const MAX_RESPONSE_BYTES = 6000;

const CUT_NOTE = "\n... cut; narrow q or in";

/** Cuts at a line break and says so, so one broad call cannot flood the agent. */
export function cap(t: string): string {
  if (Buffer.byteLength(t) <= MAX_RESPONSE_BYTES) return t;
  const room = MAX_RESPONSE_BYTES - Buffer.byteLength(CUT_NOTE);
  const cut = Buffer.from(t).subarray(0, room).toString();
  return cut.slice(0, cut.lastIndexOf("\n")) + CUT_NOTE;
}

const text = (t: string, isError = false) => ({
  content: [{ type: "text" as const, text: cap(t) }],
  isError,
});

/** Wraps a handler so a thrown error comes back as a tool error. */
const guarded =
  <A>(fn: (args: A) => Promise<string> | string) =>
  async (args: A) => {
    try {
      return text(await fn(args));
    } catch (e) {
      return text(`Error: ${(e as Error).message}`, true);
    }
  };

export function createServer(serverVersion = "0.0.0"): McpServer {
  const server = new McpServer({ name: "buzz", version: serverVersion });

  server.registerResource(
    "agents-guide",
    "buzz://AGENTS.md",
    { mimeType: "text/markdown" },
    (uri) => ({
      contents: [
        {
          uri: uri.href,
          mimeType: "text/markdown",
          text: readRepoFile("AGENTS.md"),
        },
      ],
    }),
  );

  server.registerTool(
    "buzz_find",
    {
      description:
        "Search rpc, table, route, cmd, migration. No args: counts. An exact name gives detail.",
      inputSchema: {
        q: z.string().optional().describe("substring or exact name"),
        in: z.enum(KINDS).optional(),
        page: z.number().int().min(1).optional(),
      },
    },
    guarded(({ q, in: kind, page }) => find(q, kind, page)),
  );

  server.registerTool(
    "buzz_check",
    {
      description:
        "Run turbo checks. PASS, or the failing lines. test* tasks need a scratch TEST_DATABASE_URL.",
      inputSchema: {
        tasks: z.array(z.enum(CHECK_TASKS)).min(1),
        force: z.boolean().optional().describe("skip the turbo cache"),
      },
    },
    async ({ tasks, force }) => {
      const r = await runChecks(tasks, force);
      return text(r.output, !r.ok);
    },
  );

  server.registerTool(
    "buzz_status",
    {
      description:
        "Version, workspace mismatches, main's Vercel and CI state, live footer version.",
    },
    guarded(() => status()),
  );

  return server;
}
