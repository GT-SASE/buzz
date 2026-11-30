// Writes version-fingerprint.golden.json: what the TypeScript bot hashes to name one
// version of a task, for each way Postgres writes an `updated_at`. The text is Postgres's,
// as the driver returns it; the bot's schema turns it into ISO form (`isoTimestamp`), and
// `versionFingerprint` hashes that. task_test.go requires the Go side to give the same ISO
// text and the same hash for each one, so a Confirm button shown by one backend confirms
// in the other, and sites/discord-bot/scripts/version-fingerprint-golden.test.ts requires
// this file to be what the bot gives, so it cannot drift from it.
//
// Run from sites/backend with `bun internal/bot/handlers/testdata/gen-version-fingerprint.ts`.

import { writeFileSync } from "node:fs";
import { isoTimestamp } from "../../../../../discord-bot/src/db/parsers.ts";
import { versionFingerprint } from "../../../../../discord-bot/src/tasks/shared.ts";

// Postgres drops trailing zeros of the fraction, and the fraction itself when it is zero,
// so the number of digits varies from one row to the next. The last two are the largest
// and the smallest fraction.
const POSTGRES_TEXT = [
  "2030-03-04 05:06:07+00",
  "2030-03-04 05:06:07.1+00",
  "2030-03-04 05:06:07.89012+00",
  "2030-01-10 12:00:00.123456+00",
  "2030-12-31 23:59:59.999999+00",
  "2000-01-01 00:00:00.000001+00",
];

const cases = POSTGRES_TEXT.map((postgres) => {
  const iso = isoTimestamp(postgres);
  return { postgres, iso, fingerprint: versionFingerprint(iso) };
});

writeFileSync(
  new URL("version-fingerprint.golden.json", import.meta.url),
  `${JSON.stringify(cases, null, 2)}\n`,
);
