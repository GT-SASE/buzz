"use client";

import { useQuery } from "@connectrpc/connect-query";

import { ChapterService } from "@buzz/contract/gen/buzz/v1/chapter_pb";

import {
  Figure,
  figureStrip,
  FigureSkeletons,
} from "~/app/portal/_components/figures";
import { chapterOverview, type ChapterOverview } from "~/rpc/shapes-a";

function Figures({ data }: { data: ChapterOverview }) {
  const { members, checkIns, events } = data;
  const memberWord = members.total === 1 ? "member" : "members";

  // Four zeroes describe a broken screen, not a chapter that has not run
  // anything yet.
  if (events.total === 0) {
    return (
      <div className={figureStrip}>
        <p className="text-navy-deep font-extrabold">No events yet.</p>
        <p className="text-ink-muted tabular-nums">
          {members.total} {memberWord}
        </p>
      </div>
    );
  }

  const past =
    events.past === 0
      ? "no past events yet"
      : `${events.past} past ${events.past === 1 ? "event" : "events"}`;

  return (
    <dl className={figureStrip}>
      <Figure
        label={`${memberWord}, ${members.withCheckIns} checked in`}
        value={String(members.total)}
      />
      <Figure
        label={`check-ins, ${checkIns.last30Days} in 30 days`}
        value={String(checkIns.total)}
      />
      <Figure
        label={`events, ${events.upcoming} upcoming`}
        value={String(events.total)}
      />
      {/* Already one decimal from the server; toFixed keeps the trailing zero
          so the figure does not change shape week to week. */}
      <Figure
        label={`average attendance, ${past}`}
        value={events.averageAttendance.toFixed(1)}
      />
    </dl>
  );
}

function OverviewSkeleton() {
  return (
    <>
      <p className="sr-only">Loading chapter figures.</p>
      <div aria-hidden="true">
        <FigureSkeletons />
      </div>
    </>
  );
}

/** The chapter, in figures. It loads on its own and never holds the events. */
export function Overview() {
  const overview = useQuery(
    ChapterService.method.overview,
    {},
    { select: chapterOverview },
  );

  return (
    <section aria-labelledby="chapter-overview-heading">
      <h2 id="chapter-overview-heading" className="sr-only">
        Chapter figures
      </h2>

      {/* One live region that outlives every state, so the figures landing
          after the skeleton are actually announced. */}
      <div aria-live="polite" aria-busy={overview.isPending}>
        {/* Data, if there is any, outranks the error: a failed background
            refetch should not wipe figures that are still in cache. */}
        {overview.data ? (
          <Figures data={overview.data} />
        ) : overview.error ? (
          <p className="text-ink-muted text-body-sm">
            Chapter figures could not load.
          </p>
        ) : (
          <OverviewSkeleton />
        )}
      </div>
    </section>
  );
}
