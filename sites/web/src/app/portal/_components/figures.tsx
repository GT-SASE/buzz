import { panel } from "~/app/portal/_components/styles";
import { Skeleton } from "~/components/ui/skeleton";
import { cn } from "~/lib/utils";

export const figureGrid = "grid grid-cols-2 gap-3 sm:gap-4 lg:grid-cols-4";

export function Figure({
  label,
  value,
  note,
}: {
  label: string;
  value: string;
  note: React.ReactNode;
}) {
  return (
    <div className={cn(panel, "flex flex-col p-4 sm:p-5")}>
      <dt className="text-navy-deep text-body-sm font-bold">{label}</dt>
      <dd className="mt-3">
        <span className="font-poster text-navy-deep block text-4xl leading-none tabular-nums sm:text-5xl">
          {value}
        </span>
        <span className="text-ink-muted text-body-sm mt-2 block tabular-nums">
          {note}
        </span>
      </dd>
    </div>
  );
}

/** Four placeholder figures, the same grid the real ones fill. */
export function FigureSkeletons() {
  return (
    <div className={figureGrid}>
      {[0, 1, 2, 3].map((figure) => (
        <div key={figure} className={cn(panel, "p-4 sm:p-5")}>
          <Skeleton className="h-5 w-24" />
          <Skeleton className="mt-3 h-10 w-20 sm:h-12" />
          <Skeleton className="mt-2 h-4 w-28 max-w-full" />
        </div>
      ))}
    </div>
  );
}
