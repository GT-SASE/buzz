import "server-only";

import { unstable_cache } from "next/cache";

import { pool } from "@buzz/auth/db";
import { committees } from "~/data/committees";
import { currentCommitteeCycle } from "~/lib/committee-cycle";
import { CHAPTER_ZONE } from "~/lib/event-time";
import { loadForRender } from "~/lib/render-load";
import { semesterLabel } from "~/lib/terms";

export const COMMITTEE_RECRUITING_TAG = "committee-recruiting";

const closesFormat = new Intl.DateTimeFormat("en-US", {
  weekday: "long",
  month: "long",
  day: "numeric",
  hour: "numeric",
  minute: "2-digit",
  timeZone: CHAPTER_ZONE,
});

// Throws on a database error: unstable_cache does not store a throw, so one
// transient failure is not served for the whole revalidate window.
//
// The newest few cycles, not one looked up by `semester(now)`: which of them
// is current depends on the clock, and is decided per request below.
async function fetchRecentCycles() {
  if (!process.env.DATABASE_URL) return [];
  const { rows } = await pool.query<{
    id: string;
    createdAt: Date;
    closesAt: Date;
    committees: string[];
  }>(
    `select id, "createdAt", "closesAt", committees
     from buzz_committee_cycle
     order by "createdAt" desc
     limit 4`,
  );
  return rows.map((row) => ({
    id: row.id,
    createdAt: row.createdAt.toISOString(),
    closesAt: row.closesAt.toISOString(),
    committees: row.committees,
  }));
}

const loadRecentCycles = unstable_cache(
  fetchRecentCycles,
  [COMMITTEE_RECRUITING_TAG, "v3"],
  {
    tags: [COMMITTEE_RECRUITING_TAG],
    revalidate: process.env.NODE_ENV === "production" ? 3600 : 60,
  },
);

/** "Events", "Events and Website Team", "Events, Marketing, and Treasury". */
export function listNames(names: readonly string[]) {
  if (names.length <= 2) return names.join(" and ");
  return `${names.slice(0, -1).join(", ")}, and ${names.at(-1)}`;
}

/**
 * The current committee recruiting (see `currentCommitteeCycle`), or null when
 * officers have not opened it. `open` is computed per request, so a cached row
 * still closes on time, but /join and /website-team are prerendered and served
 * for up to an hour: they wrap the notice in `RecruitingGate`, which hides it
 * once `closesAt` passes on the visitor's clock. Throws on a database error
 * (see `loadForRender`), so a blip does not publish /join without the notice.
 */
export async function getCommitteeRecruiting(now = new Date()) {
  const rows = await loadForRender(
    "committee.recruiting",
    loadRecentCycles,
    [],
  );
  const cycle = currentCommitteeCycle(
    rows.map((row) => ({
      ...row,
      createdAt: new Date(row.createdAt),
      closesAt: new Date(row.closesAt),
    })),
    now,
  );
  if (!cycle) return null;
  const offered = new Set(cycle.committees);
  const open = committees.filter((committee) => offered.has(committee.id));
  return {
    id: cycle.id,
    label: semesterLabel(cycle.id),
    closesAt: cycle.closesAt,
    closesLabel: closesFormat.format(cycle.closesAt),
    open: now.getTime() < cycle.closesAt.getTime(),
    committees: open,
    names: open.map((committee) => committee.title.replace(/ Committee$/, "")),
  };
}
