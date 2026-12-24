import { band, bandGrid } from "~/components/site/layout";
import { Skeleton } from "~/components/ui/skeleton";
import { cn } from "~/lib/utils";

/** The interior pages' shape: PageHeader's gold band, then a row of cards. */
export default function MarketingLoading() {
  return (
    <div role="status" aria-busy="true" aria-live="polite">
      <span className="sr-only">Loading page.</span>
      <div aria-hidden="true">
        <div className={cn("bg-gold-bright", band)}>
          <div className={bandGrid}>
            <div className="space-y-2">
              <Skeleton className="bg-navy-deep/15 h-[clamp(2.75rem,11vw,5.5rem)] w-4/5 rounded-lg" />
              <Skeleton className="bg-navy-deep/15 h-[clamp(2.75rem,11vw,5.5rem)] w-1/2 rounded-lg" />
            </div>
            <div className="space-y-3">
              <Skeleton className="bg-navy-deep/15 h-4 w-full rounded-full" />
              <Skeleton className="bg-navy-deep/15 h-4 w-full rounded-full" />
              <Skeleton className="bg-navy-deep/15 h-4 w-3/5 rounded-full" />
            </div>
          </div>
        </div>
        <div className="px-5 py-16 sm:px-6 lg:py-24">
          <div className="max-w-content mx-auto grid gap-5 sm:grid-cols-2 lg:grid-cols-3">
            {[0, 1, 2].map((i) => (
              <Skeleton
                key={i}
                className="bg-dino-pale h-44 w-full rounded-[1.125rem]"
              />
            ))}
          </div>
        </div>
      </div>
    </div>
  );
}
