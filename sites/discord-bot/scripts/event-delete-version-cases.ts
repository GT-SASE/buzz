// How the golden file of event delete versions is made and checked: an event and its tasks
// as the golden file describes them, the rows the bot would have read for them, and the
// fingerprint the bot's own deleteVersion gives. The generator of the file, in
// sites/backend/internal/bot/handlers/testdata, and the freshness test beside this one share
// it, so the two cannot disagree about what a case is.

import { isoTimestamp } from "../src/db/parsers.ts";
import { deleteVersion } from "../src/handlers/event.ts";
import type { EventRow, EventStatus, TaskRow } from "../src/db/types.ts";
import type { DateOnly } from "../src/lib/dates.ts";

export interface Case {
  label: string;
  name: string;
  event_date: string;
  status: EventStatus;
  truncated: boolean;
  tasks: { id: string; postgres: string }[];
}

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
