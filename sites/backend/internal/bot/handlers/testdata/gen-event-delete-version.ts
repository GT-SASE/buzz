// Writes event-delete-version.golden.json: what the TypeScript bot's deleteVersion hashes
// for an event and its tasks, the fingerprint /event delete's Confirm button carries. The
// task versions are Postgres's text, as the driver returns it, which the bot's schema turns
// into ISO form (`isoTimestamp`) before it is hashed. event_delete_version_test.go requires the Go side to
// give the same hash for each case, so a Confirm button shown by one backend confirms in the
// other, and sites/discord-bot/scripts/event-delete-version-golden.test.ts requires this
// file to be what the bot gives, so it cannot drift from it.
//
// Run from sites/backend with `bun internal/bot/handlers/testdata/gen-event-delete-version.ts`.

import { writeFileSync } from "node:fs";
import {
  fingerprintOf,
  type Case,
} from "../../../../../discord-bot/scripts/event-delete-version-cases.ts";

const char = (code: number) => String.fromCharCode(code);

// The names are the ones JSON.stringify and Go's encoding/json write differently: the
// characters Go escapes for HTML and JSONP (&, <, >, U+2028, U+2029), and the control
// characters, the quote and the backslash both escape. Postgres drops the trailing zeros
// of a fraction, and the fraction itself when it is zero, so the task versions differ in
// length.
const CASES: Case[] = [
  {
    label: "no tasks",
    name: "Fall Social",
    event_date: "2099-01-15",
    status: "active",
    truncated: false,
    tasks: [],
  },
  {
    label: "two tasks, versions of different lengths",
    name: "Spring Gala",
    event_date: "2030-03-04",
    status: "active",
    truncated: false,
    tasks: [
      {
        id: "22222222-2222-4222-8222-000000000001",
        postgres: "2030-01-10 12:00:00.123456+00",
      },
      {
        id: "22222222-2222-4222-8222-000000000002",
        postgres: "2030-03-04 05:06:07+00",
      },
    ],
  },
  {
    label: "closed, and the tasks were cut",
    name: "Old Mixer",
    event_date: "2000-01-01",
    status: "closed",
    truncated: true,
    tasks: [
      {
        id: "33333333-3333-4333-8333-000000000001",
        postgres: "2030-12-31 23:59:59.999999+00",
      },
      {
        id: "33333333-3333-4333-8333-000000000002",
        postgres: "2000-01-01 00:00:00.000001+00",
      },
      {
        id: "33333333-3333-4333-8333-000000000003",
        postgres: "2030-03-04 05:06:07.1+00",
      },
    ],
  },
  {
    label: "a name with HTML characters, a quote and a backslash",
    name: 'Q&A <night> "late" \\ shift',
    event_date: "2099-06-01",
    status: "active",
    truncated: false,
    tasks: [
      {
        id: "44444444-4444-4444-8444-000000000001",
        postgres: "2030-03-04 05:06:07.89012+00",
      },
    ],
  },
  {
    label: "a name with line separators and control characters",
    name: [
      "a",
      char(0x2028),
      "b",
      char(0x2029),
      "c",
      char(9),
      "d",
      char(1),
      "e",
      char(10),
      "f",
      char(0x7f),
    ].join(""),
    event_date: "2099-06-02",
    status: "active",
    truncated: false,
    tasks: [],
  },
  {
    label: "a name with accents, a symbol and an emoji",
    name: "Café ☕ night 😀",
    event_date: "2099-06-03",
    status: "closed",
    truncated: false,
    tasks: [],
  },
];

writeFileSync(
  new URL("event-delete-version.golden.json", import.meta.url),
  `${JSON.stringify(
    CASES.map((from) => ({ ...from, fingerprint: fingerprintOf(from) })),
    null,
    2,
  )}\n`,
);
