import type { AuditAction, PointsSource } from "./actions";

import type {
  AuditActor,
  AuditEntry,
  AuditServiceActorsResponse,
  AuditServiceLedgerResponse,
  AuditServiceLogResponse,
  LedgerEntry,
} from "@buzz/contract/gen/buzz/v1/audit_pb";
import { instant } from "~/rpc/shapes-a";
import { actionNames, sourceNames } from "./audit-text";

/**
 * The audit page's rows, as the view reads them: a `Date`, a `null` for a name
 * that is gone, and the action and source as the names the label maps are keyed
 * on. Go holds both to those lists (`tests/contract/audit-enums.test.ts`), so a
 * name outside them is a fault in the contract, not a row to show half drawn.
 */

function asAction(value: string): AuditAction {
  const action = actionNames.find((name) => name === value);
  if (!action) throw new Error(`Unknown audit action "${value}".`);
  return action;
}

function asSource(value: string): PointsSource {
  const source = sourceNames.find((name) => name === value);
  if (!source) throw new Error(`Unknown points source "${value}".`);
  return source;
}

export type LogRow = {
  id: string;
  at: Date;
  action: AuditAction;
  actorId: string;
  actorName: string | null;
  actorEmail: string | null;
  targetType: string;
  targetId: string | null;
  targetLabel: string | null;
  targetName: string | null;
  targetEmail: string | null;
  before: Record<string, unknown> | null;
  after: Record<string, unknown> | null;
};

function logRow(entry: AuditEntry): LogRow {
  return {
    id: entry.id,
    at: instant(entry.at),
    action: asAction(entry.action),
    actorId: entry.actorId,
    actorName: entry.actorName ?? null,
    actorEmail: entry.actorEmail ?? null,
    targetType: entry.targetType,
    targetId: entry.targetId ?? null,
    targetLabel: entry.targetLabel ?? null,
    targetName: entry.targetName ?? null,
    targetEmail: entry.targetEmail ?? null,
    before: entry.before ?? null,
    after: entry.after ?? null,
  };
}

export function logPage(message: AuditServiceLogResponse) {
  return { rows: message.rows.map(logRow), total: message.total };
}

export type LedgerRow = {
  id: string;
  at: Date;
  delta: number;
  reason: string;
  source: PointsSource;
  eventId: string | null;
  userId: string;
  name: string | null;
  email: string;
  actorName: string | null;
  actorEmail: string | null;
};

function ledgerRow(entry: LedgerEntry): LedgerRow {
  return {
    id: entry.id,
    at: instant(entry.at),
    delta: entry.delta,
    reason: entry.reason,
    source: asSource(entry.source),
    eventId: entry.eventId ?? null,
    userId: entry.userId,
    name: entry.name ?? null,
    email: entry.email,
    actorName: entry.actorName ?? null,
    actorEmail: entry.actorEmail ?? null,
  };
}

export function ledgerPage(message: AuditServiceLedgerResponse) {
  return {
    rows: message.rows.map(ledgerRow),
    total: message.total,
    net: message.net,
  };
}

export type Actor = {
  id: string;
  name: string | null;
  email: string | null;
};

function actor(row: AuditActor): Actor {
  return { id: row.id, name: row.name ?? null, email: row.email ?? null };
}

export function actors(message: AuditServiceActorsResponse): Actor[] {
  return message.actors.map(actor);
}
