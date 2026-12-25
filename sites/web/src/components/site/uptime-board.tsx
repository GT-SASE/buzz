"use client";

import { useEffect, useState, type ReactNode } from "react";

import { CHAPTER_ZONE } from "~/lib/event-time";
import {
  barDays,
  summarize,
  uptimeDataUrl,
  type DaySummary,
  type FeatureSummary,
  type UptimeHistory,
  type UptimeSummary,
} from "~/lib/uptime";

const headline = {
  up: {
    label: "Everything is up.",
    badge: "Operational",
    pip: "bg-emerald-600",
    badgeClass: "bg-emerald-700 text-white",
  },
  down: {
    label: "Something is down.",
    badge: "Degraded",
    pip: "bg-destructive",
    badgeClass: "bg-destructive text-white",
  },
  stale: {
    label: "No recent check.",
    badge: "Stale",
    pip: "bg-ink-muted",
    badgeClass: "bg-ink-muted text-white",
  },
} as const;

const statLabel =
  "text-eyebrow tracking-masthead text-ink-muted font-bold uppercase";

function formatPercent(value: number | null) {
  if (value === null) return "—";
  // 99.95 must not round up to a perfect 100.
  return `${(Math.floor(value * 100) / 100).toFixed(2)}%`;
}

function formatMs(value: number | null) {
  if (value === null) return "—";
  return value < 1000 ? `${value} ms` : `${(value / 1000).toFixed(1)} s`;
}

function barColor(value: number | null) {
  if (value === null) return "bg-hairline";
  if (value >= 99.5) return "bg-emerald-600";
  if (value >= 95) return "bg-gold";
  return "bg-destructive";
}

const relative = new Intl.RelativeTimeFormat("en", { numeric: "auto" });

function ago(date: Date, now: Date) {
  const minutes = Math.round((date.getTime() - now.getTime()) / 60_000);
  if (Math.abs(minutes) < 60) return relative.format(minutes, "minute");
  return relative.format(Math.round(minutes / 60), "hour");
}

const clock = new Intl.DateTimeFormat("en-US", {
  hour: "numeric",
  minute: "2-digit",
  timeZone: CHAPTER_ZONE,
  timeZoneName: "short",
});

const dayName = new Intl.DateTimeFormat("en-US", {
  weekday: "short",
  month: "short",
  day: "numeric",
  timeZone: "UTC",
});

function formatDay(date: string) {
  return dayName.format(new Date(`${date}T12:00:00Z`));
}

/**
 * The two section headings arrive as props, already rendered by the page
 * (server side), and the classes below are joined as plain strings: this file
 * must not import `cn` or `Eyebrow` (which uses it), or clsx and tailwind-merge
 * ship to every visitor of /status (9 kB gzipped). None of the joined classes
 * conflict, so the result is the same string `cn` gave.
 */
export function UptimeBoard({
  responseHeading,
  dailyHeading,
}: {
  responseHeading: ReactNode;
  dailyHeading: ReactNode;
}) {
  const [summary, setSummary] = useState<UptimeSummary | "error" | null>(
    uptimeDataUrl ? null : "error",
  );
  const [selected, setSelected] = useState<string | null>(null);
  const [attempt, setAttempt] = useState(0);

  // Library-free on purpose: this page ships no QueryClient, and react-query
  // would add its runtime to /status. The abort ends the request on unmount
  // and keeps a late answer from setting state.
  useEffect(() => {
    if (!uptimeDataUrl) return;
    const controller = new AbortController();
    const { signal } = controller;

    fetch(uptimeDataUrl, { cache: "no-store", signal })
      .then((response) => {
        if (!response.ok) throw new Error(String(response.status));
        return response.json() as Promise<UptimeHistory>;
      })
      .then((history) => {
        if (history.version !== 2) throw new Error("Unknown uptime format");
        if (!signal.aborted) setSummary(summarize(history, new Date()));
      })
      .catch(() => {
        if (!signal.aborted) setSummary("error");
      });

    return () => controller.abort();
  }, [attempt]);

  if (summary === null) {
    return (
      <div>
        <p role="status" className="text-ink-muted text-body">
          Loading the latest check…
        </p>
        <div
          aria-hidden="true"
          className="mt-6 animate-pulse space-y-8 motion-reduce:animate-none"
        >
          <div className="bg-dino-pale h-24 rounded-[1.125rem]" />
          <div className="grid grid-cols-3 gap-4 sm:gap-8">
            <div className="bg-dino-pale h-20 rounded-[1.125rem]" />
            <div className="bg-dino-pale h-20 rounded-[1.125rem]" />
            <div className="bg-dino-pale h-20 rounded-[1.125rem]" />
          </div>
          <div className="bg-dino-pale h-11 rounded-lg" />
        </div>
      </div>
    );
  }
  if (summary === "error") {
    return (
      <div
        role="alert"
        className="border-navy-deep max-w-measure rounded-[1.125rem] border-2 bg-white px-6 py-7"
      >
        <p className="text-navy-deep text-h3 font-black">
          Uptime history is not available right now.
        </p>
        <p className="text-ink-muted text-body-sm mt-2 leading-relaxed">
          The monitoring history could not be loaded. This does not mean the
          chapter website is down.
        </p>
        {uptimeDataUrl && (
          <button
            type="button"
            onClick={() => {
              setSummary(null);
              setAttempt((current) => current + 1);
            }}
            className="bg-navy hover:bg-navy-deep active:bg-navy-deep text-body-sm mt-5 inline-flex min-h-11 cursor-pointer items-center justify-center rounded-full px-6 py-2.5 font-bold text-white transition motion-safe:active:scale-[0.98]"
          >
            Try again
          </button>
        )}
      </div>
    );
  }

  const now = new Date();
  const { label, badge, pip, badgeClass } = headline[summary.state];
  const day =
    summary.days.find((entry) => entry.date === selected) ??
    summary.days.at(-1);
  const dayIndex = day ? summary.days.indexOf(day) : -1;
  // One scale for every feature, so a slower line looks slower.
  const maxMs = Math.max(
    100,
    ...summary.features.flatMap((feature) =>
      feature.recent.map((sample) => sample.ms ?? 0),
    ),
  );

  return (
    <div>
      <div className="border-navy-deep flex flex-wrap items-center justify-between gap-4 rounded-[1.125rem] border-2 bg-white px-5 py-5 shadow-[6px_6px_0_var(--navy-deep)] sm:px-6">
        <div>
          <div className="flex items-center gap-3.5">
            <span
              aria-hidden="true"
              className={`size-3 shrink-0 rounded-full ${pip}`}
            />
            <h2 className="text-navy-deep text-[clamp(1.5rem,3vw,2rem)] leading-tight font-black tracking-tight">
              {label}
            </h2>
          </div>
          <p className="text-ink-muted text-body-sm mt-1.5">
            Last checked {ago(summary.checkedAt, now)}.
          </p>
        </div>
        <span
          className={`text-eyebrow tracking-caps rounded-full px-3 py-1 font-semibold uppercase ${badgeClass}`}
        >
          {badge}
        </span>
      </div>

      <dl className="border-navy-deep mt-8 grid grid-cols-3 gap-x-3 border-t-2 sm:mt-10 sm:gap-x-8">
        {summary.windows.map((window) => (
          <div key={window.days} className="border-navy-deep border-b-2 py-5">
            <dt className={statLabel}>{window.days} days</dt>
            <dd className="text-navy-deep text-h3 mt-2 font-black tabular-nums max-[22.5rem]:text-lg">
              {formatPercent(window.percent)}
            </dd>
          </div>
        ))}
      </dl>

      {responseHeading}
      <ul className="mt-6 grid gap-10 md:grid-cols-2 md:gap-12">
        {summary.features.map((feature) => (
          <FeatureCard key={feature.id} feature={feature} maxMs={maxMs} />
        ))}
      </ul>

      {dailyHeading}
      <p className="text-ink-muted text-body-sm mt-2">
        Select a day for details.
      </p>
      <div
        role="group"
        aria-label={`Daily uptime for the last ${barDays} days`}
        className="mt-4 flex h-11 gap-px"
      >
        {summary.days.map((entry) => (
          <button
            key={entry.date}
            type="button"
            aria-pressed={entry.date === day?.date}
            aria-label={`${formatDay(entry.date)}: ${entry.percent === null ? "no data" : formatPercent(entry.percent)}`}
            title={`${formatDay(entry.date)}: ${entry.percent === null ? "no data" : formatPercent(entry.percent)}`}
            onClick={() => setSelected(entry.date)}
            onKeyDown={(event) => {
              if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") {
                return;
              }
              event.preventDefault();
              const sibling =
                event.key === "ArrowLeft"
                  ? event.currentTarget.previousElementSibling
                  : event.currentTarget.nextElementSibling;
              if (sibling instanceof HTMLButtonElement) {
                sibling.focus();
                sibling.click();
              }
            }}
            className={[
              "min-w-0 flex-1 cursor-pointer rounded-[1px] transition-opacity hover:opacity-75",
              barColor(entry.percent),
              entry.date === day?.date &&
                "ring-navy relative z-10 ring-2 ring-offset-1",
            ]
              .filter(Boolean)
              .join(" ")}
          />
        ))}
      </div>
      <div className="text-ink-muted text-eyebrow tracking-caps mt-3 flex flex-wrap items-center justify-between gap-x-6 gap-y-2 uppercase">
        <span>{barDays} days ago</span>
        <div
          aria-hidden="true"
          className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs tracking-normal normal-case max-sm:order-last max-sm:w-full"
        >
          <span className="inline-flex items-center gap-1.5">
            <span className="size-2 rounded-xs bg-emerald-600" />
            99.5%+
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="bg-gold size-2 rounded-xs" />
            95–99.5%
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="bg-destructive size-2 rounded-xs" />
            &lt; 95%
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="bg-hairline size-2 rounded-xs" />
            No data
          </span>
        </div>
        <span>Today</span>
      </div>

      {day && (
        <DayDetail
          day={day}
          previous={summary.days[dayIndex - 1]?.date}
          next={summary.days[dayIndex + 1]?.date}
          onSelect={setSelected}
        />
      )}
    </div>
  );
}

function FeatureCard({
  feature,
  maxMs,
}: {
  feature: FeatureSummary;
  maxMs: number;
}) {
  return (
    <li className="border-navy-deep border-t-2 pt-5">
      <div className="flex items-baseline justify-between gap-4">
        <h4 className="text-navy-deep text-body font-black">{feature.name}</h4>
        <span className="text-ink-muted text-body-sm flex items-center gap-2 font-medium">
          <span
            aria-hidden="true"
            className={`size-2 rounded-full ${feature.up ? "bg-emerald-600" : "bg-destructive"}`}
          />
          {feature.up ? "Up" : "Down"}
        </span>
      </div>
      <dl className="mt-3 flex flex-wrap gap-x-8 gap-y-2">
        <div>
          <dt className={statLabel}>90-day uptime</dt>
          <dd className="text-ink text-body mt-1 font-semibold tabular-nums">
            {formatPercent(feature.uptime)}
          </dd>
        </div>
        <div>
          <dt className={statLabel}>Typical response</dt>
          <dd className="text-ink text-body mt-1 font-semibold tabular-nums">
            {formatMs(feature.typicalMs)}
          </dd>
        </div>
      </dl>
      <ResponseChart feature={feature} maxMs={maxMs} />
    </li>
  );
}

const chartWidth = 300;
const dayMs = 24 * 60 * 60 * 1000;
const chartHeight = 72;

function ResponseChart({
  feature,
  maxMs,
}: {
  feature: FeatureSummary;
  maxMs: number;
}) {
  const samples = feature.recent;
  const [active, setActive] = useState<number | null>(null);

  if (samples.length === 0) {
    return <p className="text-ink-muted text-body-sm mt-4">No samples yet.</p>;
  }

  // Placed by time across a fixed 24 hours ending at the latest check, so a
  // short history sits at the right instead of stretching across the chart.
  const end = samples.at(-1)?.at.getTime() ?? 0;
  const x = (index: number) =>
    chartWidth -
    ((end - (samples[index]?.at.getTime() ?? end)) / dayMs) * chartWidth;
  const y = (ms: number) => chartHeight - (ms / maxMs) * chartHeight;

  // A failed check breaks the line instead of dropping it to zero.
  const segments: { index: number; ms: number }[][] = [];
  let run: { index: number; ms: number }[] = [];
  samples.forEach((sample, index) => {
    if (sample.ms === null) {
      if (run.length) segments.push(run);
      run = [];
    } else {
      run.push({ index, ms: sample.ms });
    }
  });
  if (run.length) segments.push(run);

  const line = (points: { index: number; ms: number }[]) =>
    points
      .map((point, i) => `${i ? "L" : "M"}${x(point.index)} ${y(point.ms)}`)
      .join(" ");

  const last = samples.at(-1);
  const shown = active === null ? null : samples[active];
  const left = (index: number) => `${(x(index) / chartWidth) * 100}%`;

  function pick(clientX: number, box: DOMRect) {
    const target = ((clientX - box.left) / box.width) * chartWidth;
    let nearest = 0;
    samples.forEach((_, index) => {
      if (Math.abs(x(index) - target) < Math.abs(x(nearest) - target)) {
        nearest = index;
      }
    });
    setActive(nearest);
  }

  return (
    <figure className="mt-5">
      {last && (
        <p className="text-ink-muted text-eyebrow text-right tabular-nums">
          Now{" "}
          <span className="text-ink font-semibold">
            {last.ms === null ? "Down" : formatMs(last.ms)}
          </span>
        </p>
      )}
      <div
        role="img"
        tabIndex={0}
        aria-label={`${feature.name} response time over the last 24 hours. Use the arrow keys to read each check.`}
        className="relative mt-1 h-18 touch-none rounded-sm"
        onPointerDown={(event) =>
          pick(event.clientX, event.currentTarget.getBoundingClientRect())
        }
        onPointerMove={(event) =>
          pick(event.clientX, event.currentTarget.getBoundingClientRect())
        }
        onPointerLeave={() => setActive(null)}
        onFocus={() => setActive((current) => current ?? samples.length - 1)}
        onBlur={() => setActive(null)}
        onKeyDown={(event) => {
          if (event.key === "Home") {
            event.preventDefault();
            setActive(0);
            return;
          }
          if (event.key === "End") {
            event.preventDefault();
            setActive(samples.length - 1);
            return;
          }
          if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
          event.preventDefault();
          const step = event.key === "ArrowLeft" ? -1 : 1;
          setActive((current) =>
            Math.min(
              samples.length - 1,
              Math.max(0, (current ?? samples.length - 1) + step),
            ),
          );
        }}
      >
        <svg
          viewBox={`0 0 ${chartWidth} ${chartHeight}`}
          preserveAspectRatio="none"
          className="absolute inset-0 size-full overflow-visible"
          aria-hidden
        >
          <line
            x1={0}
            x2={chartWidth}
            y1={chartHeight}
            y2={chartHeight}
            className="stroke-hairline"
            strokeWidth={1}
            vectorEffect="non-scaling-stroke"
          />
          {segments.map((points) => (
            <g key={points[0]?.index}>
              <path
                d={`${line(points)} L${x(points.at(-1)?.index ?? 0)} ${chartHeight} L${x(points[0]?.index ?? 0)} ${chartHeight} Z`}
                className="fill-navy/10"
              />
              <path
                d={line(points)}
                fill="none"
                className="stroke-navy"
                strokeWidth={2}
                strokeLinejoin="round"
                strokeLinecap="round"
                vectorEffect="non-scaling-stroke"
              />
            </g>
          ))}
        </svg>

        {samples.map((sample, index) =>
          sample.ms === null ? (
            <span
              key={sample.at.toISOString()}
              className="bg-destructive absolute bottom-0 h-2 w-0.5 -translate-x-1/2"
              style={{ left: left(index) }}
            />
          ) : null,
        )}

        {active === null && last?.ms != null && (
          <span
            className="bg-navy ring-paper absolute size-2 -translate-1/2 rounded-full ring-2"
            style={{
              left: "100%",
              top: `${(y(last.ms) / chartHeight) * 100}%`,
            }}
          />
        )}

        {shown && active !== null && (
          <>
            <span
              className="bg-ink-muted/40 pointer-events-none absolute inset-y-0 w-px"
              style={{ left: left(active) }}
            />
            {shown.ms !== null && (
              <span
                className="bg-navy ring-paper pointer-events-none absolute size-2 -translate-1/2 rounded-full ring-2"
                style={{
                  left: left(active),
                  top: `${(y(shown.ms) / chartHeight) * 100}%`,
                }}
              />
            )}
            <span
              className="bg-paper border-navy-deep text-body-sm pointer-events-none absolute bottom-full z-10 mb-2 rounded-lg border-2 px-3 py-2 whitespace-nowrap shadow-sm"
              style={{
                left: left(active),
                transform: `translateX(-${(x(active) / chartWidth) * 100}%)`,
              }}
            >
              <span className="text-ink block font-semibold tabular-nums">
                {shown.ms === null ? "Down" : formatMs(shown.ms)}
              </span>
              <span className="text-ink-muted block">
                {clock.format(shown.at)}
              </span>
            </span>
          </>
        )}
      </div>
      <span className="sr-only" aria-live="polite">
        {shown
          ? `${feature.name}: ${shown.ms === null ? "Down" : formatMs(shown.ms)} at ${clock.format(shown.at)}`
          : ""}
      </span>
      <figcaption className="text-ink-muted text-eyebrow tracking-caps mt-2 flex justify-between uppercase">
        <span>24 hours ago</span>
        <span>Now</span>
      </figcaption>
    </figure>
  );
}

/**
 * One step along the bars, which are too thin to tap. At either end it stays
 * focusable, so the keyboard is not dropped.
 */
function DayStep({
  label,
  to,
  path,
  onSelect,
}: {
  label: string;
  to: string | undefined;
  path: string;
  onSelect: (date: string) => void;
}) {
  return (
    <button
      type="button"
      aria-label={label}
      aria-disabled={!to}
      onClick={() => {
        if (to) onSelect(to);
      }}
      className="border-navy-deep text-navy-deep hover:bg-dino-pale active:bg-dino-pale inline-flex size-11 items-center justify-center rounded-full border-2 bg-white aria-disabled:opacity-35"
    >
      <svg
        aria-hidden="true"
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        strokeWidth={2}
        strokeLinecap="round"
        strokeLinejoin="round"
        className="size-5"
      >
        <path d={path} />
      </svg>
    </button>
  );
}

function DayDetail({
  day,
  previous,
  next,
  onSelect,
}: {
  day: DaySummary;
  previous: string | undefined;
  next: string | undefined;
  onSelect: (date: string) => void;
}) {
  return (
    <section
      aria-live="polite"
      className="border-navy-deep mt-6 grid gap-8 rounded-[1.125rem] border-2 bg-white p-4 sm:p-8 lg:grid-cols-[1fr_1.4fr]"
    >
      <div className="min-w-0">
        <div className="flex items-center justify-between gap-2">
          <h4 className="text-navy-deep text-h3 min-w-0 font-black max-[22.5rem]:text-lg">
            {formatDay(day.date)}
          </h4>
          <div className="flex shrink-0 gap-2">
            <DayStep
              label="Previous day"
              to={previous}
              path="m15 18-6-6 6-6"
              onSelect={onSelect}
            />
            <DayStep
              label="Next day"
              to={next}
              path="m9 18 6-6-6-6"
              onSelect={onSelect}
            />
          </div>
        </div>
        <p className="text-ink-muted text-body-sm mt-1">
          {day.percent === null
            ? "No checks ran this day."
            : `${formatPercent(day.percent)} of checks passed.`}
        </p>
        {day.percent !== null && (
          <div className="mt-6 overflow-x-auto">
            <table className="text-body-sm w-full">
              <thead>
                <tr className={`${statLabel} max-sm:tracking-caps text-left`}>
                  <th scope="col" className="pr-2 pb-2 font-semibold sm:pr-3">
                    Feature
                  </th>
                  <th
                    scope="col"
                    className="px-2 pb-2 text-right font-semibold sm:px-3"
                  >
                    Uptime
                  </th>
                  <th
                    scope="col"
                    className="pb-2 pl-2 text-right font-semibold sm:pl-3"
                  >
                    Average
                  </th>
                </tr>
              </thead>
              <tbody>
                {day.features.map((feature) => (
                  <tr key={feature.id} className="border-navy-deep/25 border-t">
                    <td className="text-ink py-2.5 pr-2 sm:pr-3">
                      {feature.name}
                    </td>
                    <td className="text-ink px-2 py-2.5 text-right tabular-nums sm:px-3">
                      {formatPercent(feature.percent)}
                    </td>
                    <td className="text-ink py-2.5 pl-2 text-right tabular-nums sm:pl-3">
                      {formatMs(feature.averageMs)}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      <div className="min-w-0">
        <p className={statLabel}>Failed checks</p>
        {day.incidents.length === 0 ? (
          <p className="text-ink text-body-sm mt-3">None.</p>
        ) : (
          <ol className="mt-3">
            {day.incidents.map((incident) => (
              <li
                key={`${incident.at.toISOString()}-${incident.name}`}
                className="border-navy-deep/25 text-body-sm flex flex-wrap gap-x-4 gap-y-1 border-t py-2.5"
              >
                <span className="text-ink-muted min-w-28 shrink-0 tabular-nums">
                  {clock.format(incident.at)}
                </span>
                <span className="text-ink font-semibold">{incident.name}</span>
                <span className="text-ink-muted">{incident.detail}</span>
              </li>
            ))}
          </ol>
        )}
      </div>
    </section>
  );
}
