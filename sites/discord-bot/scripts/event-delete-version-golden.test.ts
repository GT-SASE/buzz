import { readFileSync } from "node:fs";
import { describe, expect, it } from "bun:test";
import { z } from "zod";
import { isoTimestamp } from "../src/db/parsers.ts";
import {
  fingerprintOf,
  type Case,
} from "../../backend/internal/bot/handlers/testdata/gen-event-delete-version.ts";

// The Go port of /event delete (internal/bot/handlers) is checked against this file: its
// Confirm button must carry the fingerprint this bot gives the same event and tasks, so a
// prompt shown by one backend confirms in the other. The file must be what this bot gives.
// After deleteVersion or isoTimestamp changes, run
// `bun internal/bot/handlers/testdata/gen-event-delete-version.ts` from sites/backend.
const GOLDEN = new URL(
  "../../backend/internal/bot/handlers/testdata/event-delete-version.golden.json",
  import.meta.url,
);

const cases = z
  .array(
    z.object({
      label: z.string(),
      name: z.string(),
      event_date: z.string(),
      status: z.enum(["active", "closed"]),
      truncated: z.boolean(),
      tasks: z.array(z.object({ id: z.string(), postgres: z.string() })),
      fingerprint: z.string(),
    }),
  )
  .parse(JSON.parse(readFileSync(GOLDEN, "utf8")));

describe("the golden file of event delete versions", () => {
  it("holds names JSON.stringify and Go's encoder write differently", () => {
    expect(cases.length).toBeGreaterThanOrEqual(5);
    expect(cases.some((from) => /[&<>]/u.test(from.name))).toBe(true);
  });

  it.each(cases)("is what this bot hashes for $label", (from) => {
    const { fingerprint, ...input } = from;
    const given: Case = input;
    expect(fingerprintOf(given)).toBe(fingerprint);
    for (const task of given.tasks) {
      expect(isoTimestamp(task.postgres)).not.toBe(task.postgres);
    }
  });
});
