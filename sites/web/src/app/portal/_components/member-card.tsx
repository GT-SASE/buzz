import { Badge } from "~/components/ui/badge";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "~/components/ui/card";
import { Progress } from "~/components/ui/progress";
import { tierFor } from "~/data/portal";
import { site } from "~/data/site";
import { SaseMark } from "~/components/site/hive";

/**
 * The chapter membership card — the one element on the portal allowed to read as
 * a physical object rather than a panel, so it alone casts a shadow unpressed.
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
    <div className="w-full max-w-[26rem]">
      {/* The member's badge: paper stock, a strap slot and a navy band. */}
      <Card className="relative gap-0 overflow-hidden py-0 shadow-[6px_6px_0_var(--navy-deep)]">
        <div
          aria-hidden="true"
          className="border-navy-deep bg-dino-pale mx-auto mt-4 h-3 w-[4.5rem] rounded-full border-2"
        />
        <CardHeader className="bg-navy-deep mt-3.5 flex items-center justify-between gap-3 px-5 py-4 text-white sm:px-6">
          <div>
            <CardTitle className="text-xl leading-none font-extrabold">
              {site.portalName}
            </CardTitle>
            <CardDescription className="mt-1 text-[0.8125rem] text-white/75">
              {site.shortName} Member
            </CardDescription>
          </div>
          <CardAction>
            <SaseMark tile className="h-10 w-10" />
          </CardAction>
        </CardHeader>

        <CardContent className="px-5 pt-5 sm:px-6">
          <p className="text-ink-muted text-[0.8125rem] font-semibold">
            Hello, my name is
          </p>
          <p className="text-navy-deep mt-1 text-[1.75rem] leading-tight font-black tracking-tight break-words">
            {name}
          </p>
          {memberSince && (
            <p className="text-ink-muted text-body-sm mt-1">
              Member since {memberSince}
            </p>
          )}
        </CardContent>

        <CardFooter className="border-navy-deep mx-5 mt-5 mb-5 flex-wrap items-end justify-between gap-4 border-t-2 border-dashed px-0 pt-4 sm:mx-6">
          <div>
            <p className="font-poster text-navy-deep text-6xl leading-none tabular-nums">
              {totalPoints}
            </p>
            <p className="text-ink-muted text-body-sm mt-2">
              Event points, {term} · {totalEvents}{" "}
              {totalEvents === 1 ? "event" : "events"}
            </p>
          </div>
          <Badge className="bg-gold-bright text-navy-deep max-w-full shrink border-transparent px-3 py-1 text-[0.8125rem] whitespace-normal">
            Rank {tier.level} · {tier.name}
          </Badge>
        </CardFooter>
      </Card>

      {tier.pointsToNext !== null && (
        <div className="mt-4 px-1">
          <Progress
            value={Math.round(tier.progress * 100)}
            aria-label="Progress to the next tier"
          />
          <p className="text-ink-muted text-body-sm mt-2.5">
            All-time {tierPoints} pts · {tier.pointsToNext} more to reach{" "}
            {tier.next}.
          </p>
        </div>
      )}
    </div>
  );
}
