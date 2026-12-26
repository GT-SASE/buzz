import Link from "next/link";

import { display, panel } from "~/app/portal/_components/styles";
import { Progress } from "~/components/ui/progress";
import { mentorshipTierFor } from "~/data/portal";
import { cn } from "~/lib/utils";

/** KIN as one plain band on the home: the group, the points, the KIN rank. */
export function KinBand({
  role,
  points,
  groupName,
}: {
  role: "mentor" | "mentee";
  points: number;
  groupName?: string | null;
}) {
  return (
    <Link
      href="/portal/mentorship"
      className={cn(
        panel,
        "hover:bg-dino-pale flex items-center justify-between gap-4 px-4 py-3.5 motion-safe:active:translate-y-px",
      )}
    >
      <span className="min-w-0">
        <span className="text-navy-deep block text-[1.0625rem] font-extrabold break-words">
          {groupName ?? "SASE KIN"}
        </span>
        <span className="text-ink-muted block text-sm">
          {groupName
            ? `SASE KIN, ${role}`
            : role === "mentor"
              ? "Mentor"
              : "Mentee"}
        </span>
      </span>
      <span className="shrink-0 text-right">
        <span className={cn(display, "block text-[1.625rem] leading-none")}>
          {points}
          <span className="sr-only"> KIN points</span>
        </span>
        <span className="text-ink-muted block text-sm">
          {mentorshipTierFor(points).name}
        </span>
      </span>
    </Link>
  );
}

/**
 * KIN points live on this card, not on the event membership card: the two are
 * separate ledgers.
 */
export function KinCard({
  name,
  role,
  points,
  groupName,
}: {
  name: string;
  role: "mentor" | "mentee";
  points: number;
  groupName?: string | null;
}) {
  const tier = mentorshipTierFor(points);

  return (
    <div>
      <div className="border-navy-deep bg-dino-pale overflow-hidden rounded border-2">
        <div className="flex flex-wrap items-end gap-x-4 gap-y-2 p-4">
          <p className="text-navy-deep">
            <span className={cn(display, "block text-6xl leading-none")}>
              {points}
            </span>
            <span className="text-sm font-bold">KIN points</span>
          </p>
          <div className="min-w-0 flex-1">
            <p className="text-navy-deep text-xl font-extrabold break-words">
              {name}
            </p>
            <p className="text-ink-muted text-sm break-words">
              {role === "mentor" ? "Mentor" : "Mentee"}
              {groupName ? `, ${groupName}` : ""}
            </p>
          </div>
        </div>
        <p className="bg-navy-deep px-4 py-2 text-sm font-extrabold text-white">
          {tier.name}
        </p>
      </div>

      {tier.pointsToNext !== null && (
        <div className="mt-3">
          <Progress
            value={Math.round(tier.progress * 100)}
            aria-label="Progress to the next KIN rank"
          />
          <p className="text-ink-muted mt-2 text-sm">
            {tier.pointsToNext} more KIN points to {tier.next}. GBMs do not
            count.
          </p>
        </div>
      )}
    </div>
  );
}
