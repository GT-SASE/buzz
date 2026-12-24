import { panel } from "~/app/portal/_components/styles";
import { Skeleton } from "~/components/ui/skeleton";
import { cn } from "~/lib/utils";

export default function PortalShellLoading() {
  return (
    <main
      id="content"
      tabIndex={-1}
      role="status"
      aria-busy="true"
      aria-live="polite"
      className="bg-dino-pale flex min-h-[60vh] flex-1 items-center px-5 py-20 focus:shadow-none focus:outline-none sm:px-6"
    >
      <span className="sr-only">Loading portal.</span>

      <div
        aria-hidden="true"
        className={cn(panel, "mx-auto w-full max-w-md p-6")}
      >
        <Skeleton className="h-9 w-2/3 rounded-full" />
        <Skeleton className="mt-5 h-3 w-full rounded-full" />
        <Skeleton className="mt-2 h-3 w-4/5 rounded-full" />
        <Skeleton className="mt-8 h-14 w-full rounded-full" />
      </div>
    </main>
  );
}
