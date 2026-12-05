import { CHAPTER_ZONE } from "./event-time";

/**
 * Shape of uptime.json, written by scripts/uptime.mjs on the uptime-data
 * branch. A run is "up" only when every check in it passed. Day buckets use
 * the chapter's date (CHAPTER_ZONE); `totalMs` sums the response time of
 * the checks that came back up.
 */
type Bucket = { checks: number; up: number; totalMs: number };

export type UptimeHistory = {
  version: 2;
  site: string;
  checkedAt: string;
  checks: { id: string; name: string; path: string }[];
  latest: Record<string, { up: boolean; ms: number | null }>;
  recent: { at: string; ms: Record<string, number | null> }[];
  days: {
    date: string;
    checks: number;
    up: number;
    byCheck: Record<string, Bucket>;
  }[];
  incidents: { at: string; id: string; detail: string }[];
};

/**
 * Read in the browser, so the status page never runs a function. Set by
 * next.config.ts (`public-config.ts`); undefined when nothing names the
 * repository the probe publishes to.
 */
export const uptimeDataUrl: string | undefined =
  process.env.NEXT_PUBLIC_UPTIME_URL;

/** Days drawn as bars, matching what the probe keeps. */
export const barDays = 90;

/**
 * Each probe run starts the next one about ten minutes later. Past this, the
 * chain has stopped and the last result is not "current".
 */
const staleAfterMs = 45 * 60 * 1000;

/** The response chart covers this window, ending at the latest check. */
const recentWindowMs = 24 * 60 * 60 * 1000;

const chapterDate = new Intl.DateTimeFormat("en-CA", {
  timeZone: CHAPTER_ZONE,
});

export type FeatureSummary = {
  id: string;
  name: string;
  up: boolean;
  /** Over the last 90 days. */
  uptime: number | null;
  /**
   * Median of the last 24 hours, checks that came back up only. A median, so
   * one cold start does not drag the number a visitor usually gets.
   */
  typicalMs: number | null;
  /** Last 24 hours, oldest first; null where the check failed. */
  recent: { at: Date; ms: number | null }[];
};

export type DaySummary = {
  date: string;
  percent: number | null;
  features: {
    id: string;
    name: string;
    percent: number | null;
    averageMs: number | null;
  }[];
  incidents: { at: Date; name: string; detail: string }[];
};

export type UptimeSummary = {
  state: "up" | "down" | "stale";
  checkedAt: Date;
  windows: { days: number; percent: number | null }[];
  features: FeatureSummary[];
  /** Oldest first, one per day ending today. */
  days: DaySummary[];
};

function ratio(buckets: { checks: number; up: number }[]) {
  const checks = buckets.reduce((sum, bucket) => sum + bucket.checks, 0);
  if (checks === 0) return null;
  return (buckets.reduce((sum, bucket) => sum + bucket.up, 0) / checks) * 100;
}

function average(buckets: Bucket[]) {
  const up = buckets.reduce((sum, bucket) => sum + bucket.up, 0);
  if (up === 0) return null;
  return Math.round(
    buckets.reduce((sum, bucket) => sum + bucket.totalMs, 0) / up,
  );
}

function median(values: number[]) {
  if (values.length === 0) return null;
  const sorted = [...values].sort((a, b) => a - b);
  const middle = Math.floor(sorted.length / 2);
  return sorted.length % 2
    ? (sorted[middle] ?? null)
    : Math.round(((sorted[middle - 1] ?? 0) + (sorted[middle] ?? 0)) / 2);
}

export function summarize(history: UptimeHistory, now: Date): UptimeSummary {
  const checkedAt = new Date(history.checkedAt);
  const byDate = new Map(history.days.map((day) => [day.date, day]));
  const names = new Map(history.checks.map((check) => [check.id, check.name]));

  // Step back from noon UTC on the chapter's today, which is never near a
  // date line, so a DST change cannot skip or repeat a day.
  const today = new Date(`${chapterDate.format(now)}T12:00:00Z`);
  const dates: string[] = [];
  for (let back = barDays - 1; back >= 0; back--) {
    const day = new Date(today);
    day.setUTCDate(day.getUTCDate() - back);
    dates.push(day.toISOString().slice(0, 10));
  }

  const lastDays = (count: number) =>
    dates
      .slice(-count)
      .map((date) => byDate.get(date))
      .filter((day) => day !== undefined);

  // The probe keeps a fixed number of samples, which spans days when runs are
  // sparse, so cut them to the chart's 24 hours.
  const recent = history.recent.filter(
    (sample) =>
      checkedAt.getTime() - new Date(sample.at).getTime() <= recentWindowMs,
  );

  const buckets = (id: string, count: number) =>
    lastDays(count)
      .map((day) => day.byCheck[id])
      .filter((bucket) => bucket !== undefined);

  return {
    state:
      now.getTime() - checkedAt.getTime() > staleAfterMs
        ? "stale"
        : history.checks.every((check) => history.latest[check.id]?.up)
          ? "up"
          : "down",
    checkedAt,
    windows: [7, 30, 90].map((days) => ({
      days,
      percent: ratio(lastDays(days)),
    })),
    features: history.checks.map((check) => ({
      id: check.id,
      name: check.name,
      up: history.latest[check.id]?.up ?? false,
      uptime: ratio(buckets(check.id, 90)),
      typicalMs: median(
        recent.map((sample) => sample.ms[check.id]).filter((ms) => ms != null),
      ),
      recent: recent.map((sample) => ({
        at: new Date(sample.at),
        ms: sample.ms[check.id] ?? null,
      })),
    })),
    days: dates.map((date) => {
      const day = byDate.get(date);
      return {
        date,
        percent: day ? ratio([day]) : null,
        features: history.checks.map((check) => {
          const bucket = day?.byCheck[check.id];
          return {
            id: check.id,
            name: check.name,
            percent: bucket ? ratio([bucket]) : null,
            averageMs: bucket ? average([bucket]) : null,
          };
        }),
        incidents: history.incidents
          .filter(
            (incident) => chapterDate.format(new Date(incident.at)) === date,
          )
          .map((incident) => ({
            at: new Date(incident.at),
            name: names.get(incident.id) ?? incident.id,
            detail: incident.detail,
          })),
      };
    }),
  };
}
