import { readFileSync } from "node:fs";
import { describe, expect, it } from "bun:test";
import { z } from "zod";
import { isoTimestamp } from "../src/db/parsers.ts";
import { versionFingerprint } from "../src/tasks/shared.ts";

// The Go port of /task delete (internal/bot/handlers) is checked against this file: its
// Confirm button must carry the fingerprint this bot gives the same row, so a prompt
// shown by one backend confirms in the other. The file must be what this bot gives. After
// versionFingerprint or isoTimestamp changes, run
// `bun internal/bot/handlers/testdata/gen-version-fingerprint.ts` from sites/backend.
const GOLDEN = new URL(
  "../../backend/internal/bot/handlers/testdata/version-fingerprint.golden.json",
  import.meta.url,
);

const cases = z
  .array(
    z.object({
      postgres: z.string(),
      iso: z.string(),
      fingerprint: z.string(),
    }),
  )
  .parse(JSON.parse(readFileSync(GOLDEN, "utf8")));

describe("the golden file of version fingerprints", () => {
  it("holds the cases that vary in Postgres's text", () => {
    expect(cases.length).toBeGreaterThanOrEqual(4);
  });

  it.each(cases)(
    "is what this bot hashes for $postgres",
    ({ postgres, iso, fingerprint }) => {
      expect(isoTimestamp(postgres)).toBe(iso);
      expect(versionFingerprint(iso)).toBe(fingerprint);
    },
  );
});
