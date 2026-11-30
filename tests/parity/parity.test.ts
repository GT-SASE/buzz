import { afterAll, beforeAll, describe, expect, it, mock } from "bun:test";
import type { SQL } from "bun";

// The harness reads Auth.js's session callback, and next-auth reaches for
// `next/server`, which only resolves inside Next (as in tests/api/auth-session.test.ts).
mock.module("../../packages/auth/src/index.ts", () => ({
  auth: () => Promise.resolve(null),
  handlers: {},
  signIn: () => Promise.resolve(undefined),
  signOut: () => Promise.resolve(undefined),
}));
mock.module("../../packages/auth/node_modules/next-auth/index.js", () => ({}));
mock.module(
  "../../packages/auth/node_modules/next-auth/providers/google.js",
  () => ({ default: () => ({}) }),
);

const { blankDrawn, finerThanMs, normalize, startHarness } =
  await import("./harness");
const { CASES } = await import("./cases");

describe("finerThanMs", () => {
  const row = (createdAt: string, userId = createdAt) => ({
    eventId: "e",
    userId,
    createdAt,
  });

  it("names a side whose RSVP or waitlist row holds more than a millisecond", () => {
    expect(
      finerThanMs("go", {
        buzz_event_rsvp: [row("2026-11-29T18:00:00.123+00:00")],
        buzz_event_waitlist: [
          row("2026-11-29T18:00:00.123+00:00"),
          row("2026-11-29T18:00:00.123456+00:00"),
        ],
      }),
    ).toEqual([
      "go:buzz_event_waitlist[].createdAt is finer than a millisecond",
    ]);
  });

  it("lets a whole millisecond, a whole second and an empty table through", () => {
    expect(
      finerThanMs("ts", {
        buzz_event_rsvp: [
          row("2026-11-29T18:00:00+00:00"),
          row("2026-11-29T18:00:00.5+00:00"),
          row("2026-11-29T18:00:00.123+00:00"),
        ],
        buzz_event_waitlist: [],
      }),
    ).toEqual([]);
  });

  it("leaves a row the case's seed made alone, and still names one the call wrote", () => {
    const fine = "2026-11-29T18:00:00.123456+00:00";
    const seeded = { buzz_event_rsvp: [row(fine, "seeded")] };
    expect(
      finerThanMs("ts", { buzz_event_rsvp: [row(fine, "seeded")] }, seeded),
    ).toEqual([]);
    expect(
      finerThanMs(
        "ts",
        { buzz_event_rsvp: [row(fine, "seeded"), row(fine, "written")] },
        seeded,
      ),
    ).toEqual(["ts:buzz_event_rsvp[].createdAt is finer than a millisecond"]);
  });

  it("leaves the other tables to the comparison, which masks their instants", () => {
    expect(
      finerThanMs("ts", {
        buzz_event_check_in: [
          { createdAt: "2026-11-29T18:00:00.123456+00:00" },
        ],
      }),
    ).toEqual([]);
  });
});

describe("blankDrawn", () => {
  const drawn = { "buzz_x.key": /^[A-Z]{4}$/ };

  it("blanks a column of the shape a drawn value has, and keeps one that is not", () => {
    const tables = {
      buzz_x: [{ key: "ABCD" }, { key: "abcd" }, { key: null }],
    };
    expect(blankDrawn(tables, drawn)).toEqual({
      buzz_x: [{ key: "<drawn>" }, { key: "abcd" }, { key: null }],
    });
  });

  it("leaves the tables alone when a case draws nothing, and the other tables when it does", () => {
    const tables = { buzz_x: [{ key: "ABCD" }], buzz_y: [{ key: "ABCD" }] };
    expect(blankDrawn(tables, undefined)).toBe(tables);
    expect(blankDrawn(tables, drawn).buzz_y).toEqual([{ key: "ABCD" }]);
  });
});

describe("normalize", () => {
  const id = (n: number) =>
    `00000000-0000-4000-8000-${String(n).padStart(12, "0")}`;

  it("numbers ids by where they appear, so the ids drawn do not matter", () => {
    const run = (a: string, b: string) =>
      normalize(
        { event: a },
        {
          buzz_x: [
            { id: a, ref: b },
            { id: b, ref: null },
          ],
        },
      );
    expect(run(id(1), id(2))).toEqual(run(id(9), id(5)));
    expect(run(id(1), id(2)).output).toEqual({ event: "<id1>" });
  });

  it("keeps a reference from one row to another a reference", () => {
    const { tables } = normalize(null, {
      buzz_x: [
        { id: id(7), ref: id(3) },
        { id: id(3), ref: null },
      ],
    });
    const rows = (
      tables as Record<string, { id: string; ref: string | null }[]>
    ).buzz_x!;
    const pointing = rows.find((row) => row.ref !== null)!;
    expect(rows.some((row) => row.id === pointing.ref)).toBe(true);
  });

  it("blanks instants and keeps everything else", () => {
    const { output } = normalize(
      { at: new Date(0), iso: "2026-11-28T10:00:00.123+00:00", n: 3, s: "x" },
      {},
    );
    expect(output).toEqual({ at: "<ts>", iso: "<ts>", n: 3, s: "x" });
  });

  it("tells a different row from the same row", () => {
    const rows = (value: string) => normalize(null, { buzz_x: [{ value }] });
    expect(rows("a")).not.toEqual(rows("b"));
  });
});

const SLOW = 120_000;

// Needs the Go toolchain and a disposable Postgres, so only the parity job (and
// anyone who sets PARITY=1) runs it. Without TEST_DATABASE_URL it fails, not skips.
describe.skipIf(!process.env.PARITY)("parity", () => {
  let harness: Awaited<ReturnType<typeof startHarness>>;
  beforeAll(async () => {
    harness = await startHarness();
  }, SLOW);
  afterAll(() => harness.close());

  it.each(CASES.map((c) => [c.name, c] as const))(
    "%s",
    async (_name, c) => {
      expect(await harness.run(c)).toEqual({
        output: null,
        rows: [],
        writes: [],
      });
    },
    SLOW,
  );

  it(
    "reports a difference between the two answers",
    async () => {
      const wrong = {
        ...CASES.find((c) => c.as === "officer")!,
        ts: () =>
          Promise.resolve({
            id: "parity-officer",
            email: "officer@parity.test",
            name: "Parity Officer",
            role: "MEMBER",
          }),
      };
      expect(await harness.run(wrong)).toEqual({
        output: { kind: "output", fields: ["role"] },
        rows: [],
        writes: [],
      });
    },
    SLOW,
  );

  // A query that writes, as the plan's shadow rule forbids. Go has no writer to
  // show it with, so TypeScript's side writes; a side writing is caught alike.
  const writer = {
    ...CASES[0]!,
    ts: async ({ sql }: { sql: SQL }) => {
      await sql`insert into public.buzz_parity_diff (path, kind, fields) values ('x.y', 'output', '{}')`;
      return {
        id: "parity-member",
        email: "member@parity.test",
        name: "Parity Member",
        role: "MEMBER",
      };
    },
  };

  it(
    "reports a read-only case whose query writes",
    async () => {
      expect(await harness.run({ ...writer, readOnly: true })).toEqual({
        output: null,
        rows: ["buzz_parity_diff[]"],
        writes: ["ts:buzz_parity_diff[]"],
      });
    },
    SLOW,
  );

  it(
    "reports a row only one side wrote, and calls it a write only for a read-only case",
    async () => {
      expect(await harness.run({ ...writer, readOnly: false })).toEqual({
        output: null,
        rows: ["buzz_parity_diff[]"],
        writes: [],
      });
    },
    SLOW,
  );

  it(
    "seeds both sides alike, and a seeded row is not a write",
    async () => {
      const seeded = {
        ...CASES[0]!,
        seed: async (sql: SQL) => {
          await sql`insert into public.buzz_parity_diff (path, kind, fields) values ('seeded', 'error', '{code}')`;
        },
      };
      expect(await harness.run(seeded)).toEqual({
        output: null,
        rows: [],
        writes: [],
      });
    },
    SLOW,
  );
});
