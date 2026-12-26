import { FigureSkeletons } from "~/app/portal/_components/figures";
import { ruledList } from "~/app/portal/_components/styles";
import { Skeleton } from "~/components/ui/skeleton";

/** Title, figure strip, then ruled rows: the officer pages' shape. */
export default function AdminLoading() {
  return (
    <div
      role="status"
      aria-busy="true"
      aria-live="polite"
      className="max-w-content mx-auto px-5 pt-5 pb-10 sm:px-8 sm:pt-8"
    >
      <span className="sr-only">Loading admin.</span>

      <div aria-hidden="true">
        <Skeleton className="h-9 w-48 max-w-full rounded lg:h-12" />

        <div className="mt-5">
          <FigureSkeletons />
        </div>

        <div className="mt-5 flex gap-2">
          <Skeleton className="h-11 w-24 rounded" />
          <Skeleton className="h-11 w-24 rounded" />
        </div>

        <div className={`${ruledList} mt-4`}>
          {[0, 1, 2, 3].map((row) => (
            <div key={row} className="flex items-center gap-4 py-4">
              <Skeleton className="h-4 w-24 shrink-0 rounded" />
              <Skeleton className="h-4 flex-1 rounded" />
              <Skeleton className="h-11 w-32 shrink-0 rounded" />
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}
