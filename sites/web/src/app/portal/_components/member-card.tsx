import { display } from "~/app/portal/_components/styles";
import { tierFor } from "~/data/portal";
import { cn } from "~/lib/utils";

/**
 * The points card: this semester's points big, who and since when beside them,
 * and the all-time tier along the foot.
 */
export function MemberCard({
  name,
  memberSince,
  totalPoints,
  totalEvents,
  tierPoints,
  term,
}: {
  name: string;
  memberSince: string | null;
  /** This semester, from the ledger: each semester starts from zero. */
  totalPoints: number;
  totalEvents: number;
  /** All-time points. The tier is earned for good, so it never resets. */
  tierPoints: number;
  /** `Fall 2026`. */
  term: string;
}) {
  const tier = tierFor(tierPoints);

  return (
    <div className="border-navy-deep bg-dino-pale overflow-hidden rounded-xl border-2">
      <div className="flex flex-wrap items-end gap-x-4 gap-y-3 px-4 pt-[1.125rem] pb-4">
        <p>
          <span
            className={cn(
              display,
              "block text-[6.5rem] leading-[0.74] tracking-[-0.06em]",
            )}
          >
            {totalPoints}
          </span>{" "}
          <span className="text-navy-deep mt-2 block text-sm font-bold">
            {totalPoints === 1 ? "point" : "points"}
          </span>
        </p>
        {/* A third digit leaves no room beside the number, so this wraps. */}
        <div className="min-w-36 flex-1">
          <h2 className="text-navy-deep text-xl leading-tight font-extrabold break-words">
            {name}
          </h2>
          <p className="text-ink-muted mt-1 text-sm">
            {totalEvents} {totalEvents === 1 ? "event" : "events"}, {term}
          </p>
          {memberSince && (
            <p className="text-ink-muted mt-1 text-sm">Since {memberSince}</p>
          )}
        </div>
      </div>
      <p className="bg-navy-deep flex flex-wrap justify-between gap-x-4 px-4 py-2.5 text-sm font-bold text-white">
        <span>{tier.name}</span>
        {tier.next && (
          <span>
            {tier.pointsToNext} to {tier.next}
          </span>
        )}
      </p>
    </div>
  );
}
