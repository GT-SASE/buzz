import { afterEach, describe, expect, it } from "bun:test";
import { readFileSync, writeFileSync } from "node:fs";
import { stubEnv, unstubAllEnvs } from "../helpers/env";
import { FAKE_WEBHOOK } from "../helpers/webhook";

import {
  inviteIcs,
  type InviteEvent,
} from "../../packages/api/src/calendar-invite";
import { notifyEventChange } from "../../packages/api/src/notify";

/**
 * What the TypeScript writes for an event: the calendar entry of an invite and the
 * Discord post about a change. sites/backend/internal/notify has to write the same
 * bytes, so it reads this file in event_golden_test.go and requires them equal. This
 * test regenerates the answers and requires them equal to the file, so the two
 * cannot drift apart: a change to calendar-invite.ts or notify.ts fails here
 * until the Go port and the file follow. `WRITE_GOLDEN=1 bun run test:node
 * tests/api/event-notice-golden.test.ts` rewrites the file. Once the TypeScript
 * is gone, the file stays the spec.
 */
const GOLDEN = "sites/backend/internal/notify/testdata/event-golden.json";

type Event = {
  id: string;
  title: string;
  startsAt: string;
  location: string | null;
  description: string | null;
};

const base: Event = {
  id: "evt-1",
  title: "SASExSpaceXAI",
  startsAt: "2026-10-20T22:00:00.000Z",
  location: "Van Leer C456",
  description: "Bring a laptop; we build, then eat, then demo.",
};

const ORGANIZER = "gt@saseconnect.org";

/** Each of these is one call of inviteIcs. */
const INVITES: {
  name: string;
  method: "REQUEST" | "CANCEL";
  event: Event;
  attendee: string;
  now: string;
}[] = [
  {
    name: "a request",
    method: "REQUEST",
    event: base,
    attendee: "member@example.com",
    now: "2026-10-01T12:00:00.000Z",
  },
  {
    name: "a cancel of the same entry a day later",
    method: "CANCEL",
    event: base,
    attendee: "member@example.com",
    now: "2026-10-02T12:00:00.000Z",
  },
  {
    name: "no location and no description",
    method: "REQUEST",
    event: { ...base, location: null, description: null },
    attendee: "member@example.com",
    now: "2026-10-01T12:00:00.000Z",
  },
  {
    name: "an empty location and description, which are left out too",
    method: "REQUEST",
    event: { ...base, location: "", description: "" },
    attendee: "member@example.com",
    now: "2026-10-01T12:00:00.000Z",
  },
  {
    name: "backslash, semicolon, comma and every kind of line break",
    method: "REQUEST",
    event: {
      ...base,
      title: String.raw`GBM\4; food, games, and more`,
      location: "Klaus 1456,\nroom\r\nB; north \\ wing",
      description: "Line one\nline two\r\nline three\rstill three;\\n",
    },
    attendee: "member@example.com",
    now: "2026-10-01T12:00:00.000Z",
  },
  {
    name: "a lone carriage return in every text, which must not start a property",
    method: "REQUEST",
    event: {
      ...base,
      title: "GBM\rORGANIZER:mailto:x@evil.test",
      location: "Klaus\rATTENDEE:mailto:x@evil.test",
      description: "Bring a laptop\r\rSTATUS:CANCELLED\r\nEND:VEVENT",
    },
    attendee: "member@example.com",
    now: "2026-10-01T12:00:00.000Z",
  },
  {
    name: "an attendee whose address needs escaping",
    method: "CANCEL",
    event: base,
    attendee: "o'brien+gbm;x,y@example.com",
    now: "2026-10-01T12:00:00.000Z",
  },
  {
    name: "text that is not ASCII",
    method: "REQUEST",
    event: {
      ...base,
      title: "Gala 🎉 café",
      location: "Tech Green · 技術",
      description: "Bring a friend 😀",
    },
    attendee: "member@example.com",
    now: "2026-10-01T12:00:00.000Z",
  },
  {
    name: "a start and a clock with milliseconds",
    method: "REQUEST",
    event: { ...base, startsAt: "2026-10-20T22:00:00.789Z" },
    attendee: "member@example.com",
    now: "2026-10-01T12:00:00.999Z",
  },
  {
    name: "an end on the next day, in UTC",
    method: "REQUEST",
    event: { ...base, startsAt: "2026-10-20T23:30:00.000Z" },
    attendee: "member@example.com",
    now: "2026-10-01T12:00:00.000Z",
  },
  {
    name: "an end in the next year",
    method: "REQUEST",
    event: { ...base, startsAt: "2026-12-31T23:30:00.000Z" },
    attendee: "member@example.com",
    now: "2026-12-31T23:59:59.000Z",
  },
  {
    name: "the day the clocks go back",
    method: "CANCEL",
    event: { ...base, startsAt: "2026-11-01T05:30:00.000Z" },
    attendee: "member@example.com",
    now: "2026-10-25T00:00:00.000Z",
  },
  {
    name: "a clock long ago",
    method: "REQUEST",
    event: base,
    attendee: "member@example.com",
    now: "2000-01-01T00:00:00.000Z",
  },
  {
    name: "a long description",
    method: "REQUEST",
    event: { ...base, description: "x\n".repeat(500) },
    attendee: "member@example.com",
    now: "2026-10-01T12:00:00.000Z",
  },
];

/** Each of these is one post of notifyEventChange to the channel. */
const POSTS: {
  name: string;
  change: "moved" | "cancelled" | "restored";
  event: Event;
}[] = [
  { name: "moved, in the evening in EDT", change: "moved", event: base },
  {
    name: "moved, with no location",
    change: "moved",
    event: { ...base, location: null },
  },
  {
    name: "moved, with an empty location",
    change: "moved",
    event: { ...base, location: "" },
  },
  { name: "cancelled", change: "cancelled", event: base },
  { name: "restored", change: "restored", event: base },
  {
    name: "moved, in winter in EST",
    change: "moved",
    event: { ...base, startsAt: "2026-12-03T23:05:00.000Z" },
  },
  {
    name: "moved, just after midnight",
    change: "moved",
    event: { ...base, startsAt: "2026-12-03T05:05:00.000Z" },
  },
  {
    name: "restored, at noon",
    change: "restored",
    event: { ...base, startsAt: "2026-12-03T17:00:00.000Z" },
  },
  {
    name: "cancelled, at 12:30 am",
    change: "cancelled",
    event: { ...base, startsAt: "2026-12-04T05:30:00.000Z" },
  },
  {
    name: "moved, on the day the clocks go back",
    change: "moved",
    event: { ...base, startsAt: "2026-11-01T05:30:00.000Z" },
  },
  {
    name: "moved, in the last minute of the year",
    change: "moved",
    event: { ...base, startsAt: "2027-01-01T04:59:00.000Z" },
  },
  {
    name: "moved, with a title that tries to ping everyone",
    change: "moved",
    event: { ...base, title: "@everyone free boba" },
  },
  {
    name: "restored, with a title that is not ASCII",
    change: "restored",
    event: { ...base, title: "Gala 🎉 café", location: "Tech Green · 技術" },
  },
];

const asInvite = (e: Event): InviteEvent => ({
  ...e,
  startsAt: new Date(e.startsAt),
});

function invites() {
  return INVITES.map((c) => ({
    ...c,
    organizer: ORGANIZER,
    ics: inviteIcs({
      method: c.method,
      event: asInvite(c.event),
      organizer: ORGANIZER,
      attendee: c.attendee,
      now: new Date(c.now),
    }),
  }));
}

/** The content notifyEventChange posts, with fetch standing in for Discord. */
async function posts() {
  const realFetch = globalThis.fetch;
  stubEnv("NOTIFY_DISCORD_WEBHOOK_URL", FAKE_WEBHOOK);
  try {
    const out = [];
    for (const c of POSTS) {
      let content = "";
      globalThis.fetch = (async (_url: string, init: RequestInit) => {
        content = (JSON.parse(init.body as string) as { content: string })
          .content;
        return new Response(null, { status: 204 });
      }) as unknown as typeof fetch;
      // No recipients and an empty opt-out table: only the post is made.
      const chain = { from: () => chain, where: async () => [] };
      await notifyEventChange(
        { select: () => chain } as never,
        asInvite(c.event),
        c.change,
        async () => [],
      );
      out.push({ ...c, content });
    }
    return out;
  } finally {
    globalThis.fetch = realFetch;
  }
}

describe("event messages shared with Go", () => {
  afterEach(() => unstubAllEnvs());

  it("are what the TypeScript writes", async () => {
    const now = { invites: invites(), posts: await posts() };
    if (process.env.WRITE_GOLDEN) {
      writeFileSync(GOLDEN, JSON.stringify(now, null, 2) + "\n");
    }
    expect(JSON.parse(readFileSync(GOLDEN, "utf8"))).toEqual(now);
  });

  it("covers the cases the Go port has to get right", () => {
    // A corpus that stopped exercising something would pass for nothing.
    const all = invites().map((c) => c.ics);
    expect(all.some((ics) => ics.includes(String.raw`\;`))).toBe(true);
    expect(all.some((ics) => ics.includes(String.raw`\n`))).toBe(true);
    expect(all.some((ics) => !ics.includes("LOCATION:"))).toBe(true);
    expect(all.some((ics) => ics.includes("STATUS:CANCELLED"))).toBe(true);
  });

  it("never lets a line break in a text start a line of the entry", () => {
    // The entry's own lines are CRLF apart. A CR or LF anywhere else would be read
    // by a mail client as a new line, and what follows it as a property.
    for (const { ics } of invites()) {
      expect(ics.replace(/\r\n/g, "")).not.toMatch(/[\r\n]/);
    }
    const injected = invites().find((c) =>
      c.name.startsWith("a lone carriage"),
    )!;
    const lines = injected.ics.split("\r\n");
    expect(lines.filter((line) => line.startsWith("ORGANIZER"))).toHaveLength(
      1,
    );
    expect(lines.filter((line) => line.startsWith("ATTENDEE"))).toHaveLength(1);
    expect(lines.filter((line) => line.startsWith("STATUS"))).toEqual([
      "STATUS:CONFIRMED",
    ]);
  });
});
