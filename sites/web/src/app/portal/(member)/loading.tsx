import { Skeleton } from "~/components/ui/skeleton";

/** Mirrors the dashboard's card-beside-rows geometry so nothing jumps on load. */
export default function PortalLoading() {
  return (
    <div
      role="status"
      aria-busy="true"
      aria-live="polite"
      className="max-w-content mx-auto px-5 pt-5 pb-10 sm:px-6 sm:py-10"
    >
      <span className="sr-only">Loading your portal.</span>

      <div
        aria-hidden="true"
        className="grid gap-10 xl:grid-cols-[26rem_minmax(0,1fr)] xl:items-start xl:gap-14"
      >
        <Skeleton className="h-[26rem] w-full max-w-[26rem] rounded-[1.125rem] sm:h-[23.5rem]" />

        <div>
          <Skeleton className="h-[8.75rem] w-full rounded-[1.125rem]" />

          <div className="mt-10">
            <div className="border-navy-deep border-b-[3px] pb-3">
              <Skeleton className="h-4 w-36 rounded-full" />
            </div>
            {[0, 1, 2, 3, 4].map((row) => (
              <div
                key={row}
                className="border-navy-deep flex min-h-[3.25rem] items-center border-b-2 px-1"
              >
                <Skeleton className="h-4 w-32 rounded-full" />
              </div>
            ))}
          </div>

          <div className="mt-12">
            <div className="border-navy-deep flex items-baseline justify-between border-b-2 pb-3">
              <Skeleton className="h-3 w-28 rounded-full" />
            </div>
            {[0, 1, 2].map((row) => (
              <div
                key={row}
                className="border-navy-deep flex items-baseline gap-4 border-b-2 py-4"
              >
                <Skeleton className="h-3 w-32 shrink-0 rounded-full" />
                <Skeleton className="h-3 flex-1 rounded-full" />
                <Skeleton className="h-3 w-10 shrink-0 rounded-full" />
              </div>
            ))}
          </div>
        </div>
      </div>
    </div>
  );
}
