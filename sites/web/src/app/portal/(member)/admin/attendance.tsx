"use client";

import { useQuery } from "@connectrpc/connect-query";
import { keepPreviousData } from "@tanstack/react-query";
import { useState } from "react";

import {
  ChapterService,
  type ChapterServiceAttendanceResponse,
} from "@buzz/contract/gen/buzz/v1/chapter_pb";

import { choice, sectionTitle } from "~/app/portal/_components/styles";
import { Skeleton } from "~/components/ui/skeleton";
import { cn } from "~/lib/utils";
import { turnout as turnoutView, type Turnout } from "~/rpc/shapes-a";
import { Legend, RsvpBars, TurnoutChart, TurnoutTable } from "./turnout-charts";

type Attendance = ChapterServiceAttendanceResponse;
/** The windows `ChapterService` takes, which its requests and answers spell as text. */
type Period = "30d" | "90d" | "semester" | "all";

const periods: { id: Period; label: string }[] = [
  { id: "30d", label: "30 days" },
  { id: "90d", label: "90 days" },
  { id: "semester", label: "School year" },
  { id: "all", label: "All time" },
];

function PeriodSwitch({
  value,
  onChange,
}: {
  value: Period;
  onChange: (period: Period) => void;
}) {
  return (
    <div
      role="radiogroup"
      aria-label="Attendance period"
      className="flex gap-1"
    >
      {periods.map((period) => (
        <button
          key={period.id}
          type="button"
          role="radio"
          aria-checked={period.id === value}
          onClick={() => onChange(period.id)}
          // Four in one row, down to a 320px phone.
          className={cn(choice, "max-sm:flex-auto max-sm:px-1")}
        >
          {period.label}
        </button>
      ))}
    </div>
  );
}

/** One sentence instead of a second row of tiles under the chapter figures. */
function PeriodSummary({ data }: { data: Attendance }) {
  return (
    <p className="text-navy-deep text-body">
      <span className="font-semibold tabular-nums">{data.checkIns}</span>{" "}
      {data.checkIns === 1 ? "check-in" : "check-ins"} from{" "}
      <span className="font-semibold tabular-nums">{data.uniqueMembers}</span>{" "}
      {data.uniqueMembers === 1 ? "member" : "members"} across{" "}
      <span className="font-semibold tabular-nums">{data.events}</span>{" "}
      {data.events === 1 ? "event" : "events"}, about{" "}
      <span className="font-semibold tabular-nums">
        {data.averageAttendance.toFixed(1)}
      </span>{" "}
      per event.
    </p>
  );
}

const panel = "border-sand border-t pt-5";

function Charts({ turnout }: { turnout: Turnout }) {
  return (
    <div className="mt-6 grid gap-6">
      <section aria-labelledby="turnout-heading" className={panel}>
        <div className="flex flex-wrap items-baseline justify-between gap-3">
          <h3
            id="turnout-heading"
            className="text-navy-deep text-body font-extrabold"
          >
            Check-ins per event
          </h3>
          <Legend />
        </div>
        <div className="mt-4">
          <TurnoutChart events={turnout.events} />
        </div>
        <details className="mt-4">
          <summary className="text-navy-deep text-body-sm flex min-h-11 cursor-pointer items-center font-bold underline underline-offset-4">
            Show as table
          </summary>
          <div className="mt-3">
            <TurnoutTable events={turnout.events} />
          </div>
        </details>
      </section>

      <section aria-labelledby="rsvp-heading" className={panel}>
        <h3
          id="rsvp-heading"
          className="text-navy-deep text-body font-extrabold"
        >
          RSVPs for upcoming events
        </h3>
        <div className="mt-4">
          {turnout.upcoming.length > 0 ? (
            <RsvpBars upcoming={turnout.upcoming} />
          ) : (
            <p className="text-ink-muted text-body-sm">No upcoming events.</p>
          )}
        </div>
      </section>
    </div>
  );
}

function AttendanceBody({
  data,
  turnout,
}: {
  data: Attendance;
  turnout: Turnout | undefined;
}) {
  if (data.events === 0) {
    return (
      <p className="text-ink-muted text-body max-w-measure mt-6">
        No events in this window. Archived events and campus listings are not
        counted.
      </p>
    );
  }

  return (
    <div className="mt-6">
      <PeriodSummary data={data} />
      {turnout && <Charts turnout={turnout} />}
      {data.events > data.series.length ? (
        <p className="text-ink-muted text-body-sm mt-6 tabular-nums">
          Showing the {data.series.length} most recent of {data.events} events.
        </p>
      ) : null}
    </div>
  );
}

function AttendanceSkeleton() {
  return (
    <div aria-hidden="true" className="mt-6">
      <Skeleton className="h-5 w-3/4 max-w-lg" />
      <div className="border-sand mt-6 border-t pt-5">
        <Skeleton className="h-4 w-40" />
        <Skeleton className="mt-4 h-52 w-full" />
      </div>
    </div>
  );
}

/** Attendance over a chosen window: the events page's Turnout view. */
export function Attendance() {
  const [period, setPeriod] = useState<Period>("semester");
  const attendance = useQuery(
    ChapterService.method.attendance,
    { period },
    { placeholderData: keepPreviousData },
  );
  const turnout = useQuery(
    ChapterService.method.turnout,
    { period },
    { select: turnoutView, placeholderData: keepPreviousData },
  );

  return (
    <section aria-labelledby="attendance-heading" className="mt-6">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <h2 id="attendance-heading" className={sectionTitle}>
          Attendance over time
        </h2>
        <PeriodSwitch value={period} onChange={setPeriod} />
      </div>

      <div aria-live="polite" aria-busy={attendance.isPending}>
        {attendance.data ? (
          <AttendanceBody data={attendance.data} turnout={turnout.data} />
        ) : attendance.error ? (
          <p className="text-ink-muted text-body-sm mt-6">
            Attendance could not load.
          </p>
        ) : (
          <>
            <p className="sr-only">Loading attendance.</p>
            <AttendanceSkeleton />
          </>
        )}
      </div>
    </section>
  );
}
