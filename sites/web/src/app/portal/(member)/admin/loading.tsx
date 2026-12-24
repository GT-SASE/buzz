import { FigureSkeletons } from "~/app/portal/_components/figures";
import { Skeleton } from "~/components/ui/skeleton";

/** Officer overview geometry — avoids flashing the member dashboard skeleton. */
export default function AdminLoading() {
  return (
    <div
      role="status"
      aria-busy="true"
      aria-live="polite"
      className="max-w-content mx-auto px-5 pt-5 pb-10 sm:px-6 sm:pt-10"
    >
      <span className="sr-only">Loading admin.</span>

      <div aria-hidden="true">
        <div className="border-navy-deep border-b-[3px] pb-4 sm:pb-5">
          <Skeleton className="h-10 w-64 max-w-full sm:h-14" />
          <Skeleton className="mt-3 h-4 w-80 max-w-full rounded-full" />
        </div>

        <div className="mt-8">
          <FigureSkeletons />
        </div>

        <div className="mt-10">
          <div className="border-navy-deep flex items-baseline justify-between border-b-[3px] pb-3">
            <Skeleton className="h-4 w-28 rounded-full" />
            <Skeleton className="h-4 w-20 rounded-full" />
          </div>
          {[0, 1, 2, 3].map((row) => (
            <div
              key={row}
              className="border-navy-deep flex items-baseline gap-4 border-b-2 py-4"
            >
              <Skeleton className="h-3 w-40 shrink-0 rounded-full" />
              <Skeleton className="h-3 flex-1 rounded-full" />
              <Skeleton className="h-3 w-16 shrink-0 rounded-full" />
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}
