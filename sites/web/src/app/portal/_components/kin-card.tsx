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
import { SaseMark } from "~/components/site/hive";
import { mentorshipTierFor } from "~/data/portal";

/**
 * KIN points live on this card, not on the event membership card. Pale and
 * flat so the two objects cannot be read as the same ledger.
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
    <div className="w-full max-w-[26rem]">
      <Card className="bg-dino-pale text-navy-deep gap-0 overflow-hidden py-0">
        <CardHeader className="border-navy-deep flex items-center justify-between gap-3 border-b-2 px-5 py-4 sm:px-6 [.border-b]:pb-4">
          <div>
            <CardTitle className="text-xl leading-none font-extrabold">
              SASE KIN
            </CardTitle>
            <CardDescription className="text-ink-muted mt-1 text-[0.8125rem] font-bold">
              {role === "mentor" ? "Mentor" : "Mentee"}
            </CardDescription>
          </div>
          <CardAction>
            <SaseMark tile className="h-10 w-10" />
          </CardAction>
        </CardHeader>

        <CardContent className="border-navy-deep border-b-2 px-5 py-4 sm:px-6">
          <p className="text-2xl leading-tight font-black tracking-tight break-words">
            {name}
          </p>
          <p className="text-ink-muted text-body-sm mt-1">
            {groupName ?? "Separate from event points"}
          </p>
        </CardContent>

        <CardFooter className="flex-wrap items-end justify-between gap-4 px-5 py-4 sm:px-6">
          <div>
            <p className="font-poster text-gold-ink text-5xl leading-none tabular-nums">
              {points}
            </p>
            <p className="text-ink-muted text-body-sm mt-2">KIN points</p>
          </div>
          <Badge className="max-w-full shrink px-3 py-1 text-[0.8125rem] whitespace-normal">
            {tier.name}
          </Badge>
        </CardFooter>
      </Card>

      {tier.pointsToNext !== null && (
        <div className="mt-4 px-1">
          <Progress
            value={Math.round(tier.progress * 100)}
            aria-label="Progress to the next KIN rank"
          />
          <p className="text-ink-muted text-body-sm mt-2.5">
            {tier.pointsToNext} more KIN points to reach {tier.next}. Meetings
            only. GBMs do not count here.
          </p>
        </div>
      )}
    </div>
  );
}
