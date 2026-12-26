import { ruledList } from "~/app/portal/_components/styles";
import { Skeleton } from "~/components/ui/skeleton";

/** Mirrors the home: points card and check-in, then the tabs and their rows. */
export default function PortalLoading() {
  return (
    <div
      role="status"
      aria-busy="true"
      aria-live="polite"
      className="max-w-content mx-auto px-4 pt-1 pb-10 sm:px-6 lg:py-8"
    >
      <span className="sr-only">Loading your portal.</span>

      <div
        aria-hidden="true"
        className="mx-auto grid max-w-xl gap-6 lg:max-w-none lg:grid-cols-[22rem_minmax(0,1fr)] lg:items-start lg:gap-10 xl:grid-cols-[26rem_minmax(0,1fr)] xl:gap-12"
      >
        <div className="grid gap-5">
          <Skeleton className="h-[9.5rem] w-full rounded-xl" />
          <Skeleton className="h-14 w-full rounded" />
          <Skeleton className="h-[4.5rem] w-full rounded" />
        </div>

        <div>
          <Skeleton className="h-11 w-full rounded" />
          <div className={ruledList}>
            {[0, 1, 2].map((row) => (
              <div key={row} className="flex items-center gap-3 py-4">
                <div className="grid flex-1 gap-2">
                  <Skeleton className="h-4 w-2/3 rounded" />
                  <Skeleton className="h-3 w-1/2 rounded" />
                </div>
                <Skeleton className="h-11 w-20 shrink-0 rounded" />
              </div>
            ))}
          </div>
        </div>
      </div>
    </div>
  );
}
