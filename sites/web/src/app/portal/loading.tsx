import { Skeleton } from "~/components/ui/skeleton";

export default function PortalShellLoading() {
  return (
    <main
      id="content"
      tabIndex={-1}
      role="status"
      aria-busy="true"
      aria-live="polite"
      className="bg-cream flex min-h-[60vh] flex-1 items-center px-5 py-20 focus:shadow-none focus:outline-none sm:px-6"
    >
      <span className="sr-only">Loading portal.</span>

      <div aria-hidden="true" className="mx-auto w-full max-w-lg">
        <Skeleton className="h-9 w-2/3 rounded-full" />
        <Skeleton className="mt-5 h-3 w-full rounded-full" />
        <Skeleton className="mt-2 h-3 w-4/5 rounded-full" />
        <Skeleton className="mt-8 h-11 w-full rounded-lg" />
      </div>
    </main>
  );
}
