import { ruledList } from "~/app/portal/_components/styles";
import { formatDay } from "~/app/portal/_lib/format";

export type EventRow = {
  key: string;
  title: string;
  at: Date;
  points: number;
  note?: string | null;
};

/** Events already attended, one ruled row each: name, day, points. */
export function EventRows({
  label,
  rows,
  empty,
  totalCount,
}: {
  /** Names the list for a screen reader. */
  label: string;
  rows: EventRow[];
  empty: string;
  /** True total when the caller knows it; the rows may be a capped slice of it. */
  totalCount?: number;
}) {
  if (rows.length === 0) {
    return <p className="text-ink-muted py-4">{empty}</p>;
  }

  return (
    <>
      <ul aria-label={label} className={ruledList}>
        {rows.map((row) => (
          <li key={row.key} className="flex min-h-14 items-center gap-3 py-2">
            <div className="min-w-0 flex-1">
              <p className="break-words">{row.title}</p>
              {row.note && (
                <p className="text-ink-muted text-[0.8125rem]">{row.note}</p>
              )}
            </div>
            <p className="text-ink-muted shrink-0 text-sm tabular-nums">
              {formatDay(row.at)}
            </p>
            <p className="text-navy-deep shrink-0 font-extrabold tabular-nums">
              +{row.points}
            </p>
          </li>
        ))}
      </ul>
      {totalCount !== undefined && rows.length < totalCount && (
        <p className="text-ink-muted mt-3 text-sm">
          Showing the {rows.length} most recent of {totalCount} events.
        </p>
      )}
    </>
  );
}
