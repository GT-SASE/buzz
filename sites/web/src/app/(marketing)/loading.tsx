import { Skeleton } from "~/components/ui/skeleton";

/** Simple public-site skeleton matching interior PageHeader + section rhythm. */
export default function MarketingLoading() {
  return (
    <div
      role="status"
      aria-busy="true"
      aria-live="polite"
      className="max-w-content mx-auto px-5 py-10 sm:px-6 sm:py-16"
    >
      <span className="sr-only">Loading page.</span>
      <div
        aria-hidden="true"
        className="rule-heavy grid gap-x-16 gap-y-6 pt-8 lg:grid-cols-[1.35fr_1fr] lg:items-end"
      >
        <div className="space-y-3">
          <Skeleton className="h-10 w-3/4 max-w-lg rounded-lg sm:h-12" />
          <Skeleton className="h-10 w-1/2 max-w-xs rounded-lg sm:h-12" />
        </div>
        <div className="space-y-2.5 lg:pb-2">
          <Skeleton className="h-4 w-full rounded-full" />
          <Skeleton className="h-4 w-4/5 rounded-full" />
        </div>
      </div>
      <div
        aria-hidden="true"
        className="mt-14 grid gap-6 sm:grid-cols-2 lg:grid-cols-3"
      >
        {[0, 1, 2].map((i) => (
          <Skeleton key={i} className="h-44 w-full rounded-xl" />
        ))}
      </div>
    </div>
  );
}
