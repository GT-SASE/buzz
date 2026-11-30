import { afterEach, describe, expect, it, mock } from "bun:test";
import { readFileSync, writeFileSync } from "node:fs";
import { stubEnv, unstubAllEnvs } from "../helpers/env";
import { FAKE_WEBHOOK } from "../helpers/webhook";

type Message = { to: string; subject: string; text: string };

/** What the fake transport was handed. */
const sent: Message[] = [];

mock.module("nodemailer", () => ({
  default: {
    createTransport: () => ({
      sendMail: async (message: Message) => {
        sent.push(message);
      },
    }),
  },
}));

const { notifyElectionPhase } = await import("../../packages/api/src/notify");

/**
 * What the TypeScript writes when an election changes phase: the email of each
 * member and the post to the channel. sites/backend/internal/notify has to write
 * the same bytes, so it reads this file in election_test.go and requires them
 * equal. This test regenerates the answers and requires them equal to the file, so
 * the two cannot drift apart: a change to ELECTION_COPY in notify.ts fails here
 * until the Go port and the file follow. `WRITE_GOLDEN=1 bun test
 * tests/api/election-notice-golden.test.ts` rewrites the file. Once the TypeScript
 * is gone, the file stays the spec.
 *
 * The Subject is what the TypeScript hands nodemailer, which writes a line break
 * in a header as a space; the Go port does that on its side.
 */
const GOLDEN = "sites/backend/internal/notify/testdata/election-golden.json";

const BOARD = "Board 2026";

const CASES: { name: string; title: string; phase: string }[] = [
  { name: "nominating", title: BOARD, phase: "nominating" },
  { name: "voting", title: BOARD, phase: "voting" },
  { name: "published", title: BOARD, phase: "published" },
  { name: "closing the polls is not announced", title: BOARD, phase: "closed" },
  {
    name: "a title that is not ASCII",
    title: "Board \u{1F389} café 技術",
    phase: "voting",
  },
  {
    name: "a title with markup, quotes and a template",
    title: 'Board <2026> & "friends" ${year} `x` \\n',
    phase: "nominating",
  },
  {
    name: "a title that tries to ping everyone",
    title: "@everyone free boba",
    phase: "published",
  },
  {
    name: "a title of 120 characters",
    title: "a".repeat(120),
    phase: "voting",
  },
  {
    name: "a title with line breaks inside",
    title: "Board\r\n\nBcc: all@example.com\rEnd",
    phase: "voting",
  },
  {
    name: "a title with line breaks, published",
    title: "Board\nResults",
    phase: "published",
  },
];

/** What notifyElectionPhase sent for each case, with fetch standing in for Discord. */
async function messages() {
  const realFetch = globalThis.fetch;
  stubEnv("GMAIL_USER", "chapter@example.com");
  stubEnv("GMAIL_APP_PASSWORD", "app-password");
  stubEnv("NOTIFY_DISCORD_WEBHOOK_URL", FAKE_WEBHOOK);
  try {
    const out = [];
    for (const c of CASES) {
      sent.length = 0;
      let post: string | null = null;
      globalThis.fetch = (async (_url: string, init: RequestInit) => {
        post = (JSON.parse(init.body as string) as { content: string }).content;
        return new Response(null, { status: 204 });
      }) as unknown as typeof fetch;
      // One member and an empty opt-out table.
      const chain = { from: () => chain, where: async () => [] };
      await notifyElectionPhase(
        { select: () => chain } as never,
        { title: c.title },
        c.phase as never,
        async () => [{ id: "m0", email: "m0@example.com" }],
      );
      out.push({
        ...c,
        subject: sent[0]?.subject ?? null,
        text: sent[0]?.text ?? null,
        post,
      });
    }
    return out;
  } finally {
    globalThis.fetch = realFetch;
  }
}

describe("election messages shared with Go", () => {
  afterEach(() => unstubAllEnvs());

  it("are what the TypeScript writes", async () => {
    const now = { messages: await messages() };
    if (process.env.WRITE_GOLDEN) {
      writeFileSync(GOLDEN, JSON.stringify(now, null, 2) + "\n");
    }
    expect(JSON.parse(readFileSync(GOLDEN, "utf8"))).toEqual(now);
  });

  it("covers the cases the Go port has to get right", async () => {
    // A corpus that stopped exercising something would pass for nothing.
    const all = await messages();
    expect(all.filter((m) => m.subject === null)).toHaveLength(1);
    expect(all.some((m) => /[\r\n]/.test(m.subject ?? ""))).toBe(true);
    expect(all.some((m) => /[^\x00-\x7f]/.test(m.text ?? ""))).toBe(true);
    for (const phase of ["nominating", "voting", "published"]) {
      expect(all.some((m) => m.phase === phase && m.subject !== null)).toBe(
        true,
      );
    }
  });
});
