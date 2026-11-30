// Writes event-delete-version.golden.json: what the TypeScript bot's deleteVersion hashes
// for an event and its tasks, the fingerprint /event delete's Confirm button carries. The
// task versions are Postgres's text, as the driver returns it, which the bot's schema turns
// into ISO form (`isoTimestamp`) before it is hashed. event_test.go requires the Go side to
// give the same hash for each case, so a Confirm button shown by one backend confirms in the
// other, and sites/discord-bot/scripts/event-delete-version-golden.test.ts requires this
// file to be what the bot gives, so it cannot drift from it.
//
// Run from sites/backend with `bun internal/bot/handlers/testdata/gen-event-delete-version.ts`.

import { writeFileSync } from "node:fs";
import { isoTimestamp } from "../../../../../discord-bot/src/db/parsers.ts";
import { deleteVersion } from "../../../../../discord-bot/src/handlers/event.ts";
import type {
  EventRow,
  EventStatus,
  TaskRow,
} from "../../../../../discord-bot/src/db/types.ts";
import type { DateOnly } from "../../../../../discord-bot/src/lib/dates.ts";

const char = (code: number) => String.fromCharCode(code);

export interface Case {
  label: string;
  name: string;
  event_date: string;
  status: EventStatus;
  truncated: boolean;
  tasks: { id: string; postgres: string }[];
}

// The names are the ones JSON.stringify and Go's encoding/json write differently: the
// characters Go escapes for HTML and JSONP (&, <, >, U+2028, U+2029), and the control
// characters, the quote and the backslash both escape. Postgres drops the trailing zeros
// of a fraction, and the fraction itself when it is zero, so the task versions differ in
// length.
export const CASES: Case[] = [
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

export function eventRow(from: Case): EventRow {
  return {
    id: "11111111-1111-4111-8111-111111111111",
    guild_id: "300000000000000001",
    channel_id: "300000000000000002",
    name: from.name,
    event_date: from.event_date as DateOnly,
    thread_id: null,
    overview_message_id: null,
    status: from.status,
    thread_status: "active",
    created_by: "300000000000000003",
    deleted_at: null,
    created_at: "2026-01-01T00:00:00+00:00",
  };
}

export function taskRows(from: Case): TaskRow[] {
  return from.tasks.map((task) => ({
    id: task.id,
    event_id: "11111111-1111-4111-8111-111111111111",
    guild_id: "300000000000000001",
    assignee_id: "300000000000000004",
    description: "Book the room",
    due_date: "2099-01-10" as DateOnly,
    status: "open",
    completed_at: null,
    created_by: "300000000000000003",
    deleted_at: null,
    updated_at: isoTimestamp(task.postgres),
  }));
}

export function fingerprintOf(from: Case): string {
  return deleteVersion(eventRow(from), {
    rows: taskRows(from),
    truncated: from.truncated,
  });
}

if (import.meta.main) {
  writeFileSync(
    new URL("event-delete-version.golden.json", import.meta.url),
    `${JSON.stringify(
      CASES.map((from) => ({ ...from, fingerprint: fingerprintOf(from) })),
      null,
      2,
    )}\n`,
  );
}
