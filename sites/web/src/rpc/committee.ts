import {
  CommitteeId,
  CommitteeStatus,
  type CommitteeApplication,
  type CommitteeApplicationRow,
  type CommitteeExportRow,
  type CommitteeServiceCyclesResponse,
  type CommitteeServiceExportCycleResponse,
  type CommitteeServiceMineResponse,
} from "@buzz/contract/gen/buzz/v1/committee_pb";

import type { PublicCommitteeId } from "~/data/committees";
import { enumMap, toDate, toRequiredDate } from "./common";

/** Where an application stands, in the words the pages use. */
export type CommitteeApplicationStatus =
  "submitted" | "interviewing" | "accepted" | "declined" | "withdrawn";

export const committeeId = enumMap([
  [CommitteeId.EVENTS, "events"],
  [CommitteeId.MARKETING, "marketing"],
  [CommitteeId.TREASURY, "treasury"],
  [CommitteeId.WEBSITE, "website"],
] as const satisfies readonly (readonly [CommitteeId, PublicCommitteeId])[]);

export const committeeStatus = enumMap([
  [CommitteeStatus.SUBMITTED, "submitted"],
  [CommitteeStatus.INTERVIEWING, "interviewing"],
  [CommitteeStatus.ACCEPTED, "accepted"],
  [CommitteeStatus.DECLINED, "declined"],
  [CommitteeStatus.WITHDRAWN, "withdrawn"],
] as const satisfies readonly (readonly [
  CommitteeStatus,
  CommitteeApplicationStatus,
])[]);

/** A picked set of committees as a request carries it (`CommitteeIdList`). */
export const committeeList = (picked: readonly PublicCommitteeId[]) => ({
  ids: picked.map(committeeId.value),
});

type Fields = Omit<CommitteeApplication, "$typeName" | "$unknown">;

/** A member's own application, which is also the head of an officer's row. */
export function toApplication(m: Fields) {
  return {
    id: m.id,
    discordHandle: m.discordHandle,
    wantsEvents: m.wantsEvents,
    wantsMarketing: m.wantsMarketing,
    wantsTreasury: m.wantsTreasury,
    wantsWebsite: m.wantsWebsite,
    eventsWhy: m.eventsWhy ?? null,
    eventsCollabs: m.eventsCollabs ?? null,
    marketingWhy: m.marketingWhy ?? null,
    marketingConnections: m.marketingConnections ?? null,
    treasuryWhy: m.treasuryWhy ?? null,
    websiteWhy: m.websiteWhy ?? null,
    websiteLinks: m.websiteLinks ?? null,
    otherOrgs: m.otherOrgs ?? null,
    comments: m.comments ?? null,
    status: committeeStatus.name(m.status),
    submittedAt: toRequiredDate(m.submittedAt),
  };
}

/** An application as an officer reads it: with who applied and the notes. */
export function toApplicationRow(
  m: Omit<CommitteeApplicationRow, "$typeName" | "$unknown">,
) {
  return {
    ...toApplication(m),
    officerNotes: m.officerNotes ?? null,
    name: m.name ?? null,
    email: m.email,
  };
}
export type ApplicationRow = ReturnType<typeof toApplicationRow>;

export function toApplicationRows(m: { rows: CommitteeApplicationRow[] }) {
  return m.rows.map(toApplicationRow);
}

export function toMine(m: CommitteeServiceMineResponse) {
  return {
    application: m.application ? toApplication(m.application) : null,
    cycle: m.cycle ?? null,
    label: m.label,
    closesAt: toDate(m.closesAt),
    committees: m.committees.map(committeeId.name),
    open: m.open,
  };
}

export function toCycles(m: CommitteeServiceCyclesResponse) {
  return {
    current: m.current,
    currentLabel: m.currentLabel,
    openable: m.openable.map(({ id, label }) => ({ id, label })),
    cycles: m.cycles.map((cycle) => ({
      id: cycle.id,
      label: cycle.label,
      closesAt: toRequiredDate(cycle.closesAt),
      committees: cycle.committees.map(committeeId.name),
      open: cycle.open,
      applications: cycle.applications,
    })),
  };
}
export type Cycles = ReturnType<typeof toCycles>;

function toExportRow(m: CommitteeExportRow) {
  return {
    name: m.name ?? null,
    email: m.email,
    discordHandle: m.discordHandle,
    wantsEvents: m.wantsEvents,
    wantsMarketing: m.wantsMarketing,
    wantsTreasury: m.wantsTreasury,
    wantsWebsite: m.wantsWebsite,
    eventsWhy: m.eventsWhy ?? null,
    eventsCollabs: m.eventsCollabs ?? null,
    marketingWhy: m.marketingWhy ?? null,
    marketingConnections: m.marketingConnections ?? null,
    treasuryWhy: m.treasuryWhy ?? null,
    websiteWhy: m.websiteWhy ?? null,
    websiteLinks: m.websiteLinks ?? null,
    otherOrgs: m.otherOrgs ?? null,
    comments: m.comments ?? null,
    status: committeeStatus.name(m.status),
    officerNotes: m.officerNotes ?? null,
    submittedAt: toRequiredDate(m.submittedAt),
  };
}

export function toExport(m: CommitteeServiceExportCycleResponse) {
  return { rows: m.rows.map(toExportRow), truncated: m.truncated };
}
