import type { Metadata } from "next";

import { Button, SaseDino } from "~/components/site";
import { cn } from "~/lib/utils";

export const notFoundMetadata: Metadata = {
  title: "Page not found",
  robots: { index: false },
};

/**
 * The 404 content, with no chrome. Two not-found files render it: the root one
 * wraps it in the public nav and footer for URLs that match no route, and
 * (marketing)'s renders it bare because that layout already supplies them.
 */
export function NotFoundBody({ className }: { className?: string }) {
  return (
    <section
      // The footer reads this and leaves its own dino out.
      data-not-found
      className={cn(
        "bg-gold-bright text-navy-deep flex min-h-[60vh] items-center px-5 py-20 sm:px-6",
        className,
      )}
    >
      <div className="max-w-content mx-auto w-full">
        <div className="flex items-end justify-between gap-4 sm:gap-6">
          <p className="font-poster text-[clamp(6rem,30vw,16rem)] leading-[0.8]">
            404
          </p>
          <SaseDino className="h-24 sm:h-40" />
        </div>
        <div className="border-navy-deep mt-8 grid gap-x-14 gap-y-4 border-t-[6px] pt-8 lg:grid-cols-[7fr_4fr] lg:items-end">
          <h1 className="font-poster text-[clamp(2.1875rem,7vw,4.5rem)] leading-[0.9]">
            We could not find that page.
          </h1>
          <p className="text-lead max-w-measure">The link may be outdated.</p>
        </div>
        <div className="mt-10 flex flex-col gap-3 sm:flex-row sm:flex-wrap">
          <Button href="/" className="w-full justify-center sm:w-auto">
            Back home
          </Button>
          <Button
            href="/events"
            variant="frame"
            className="w-full justify-center bg-white sm:w-auto"
          >
            See events
          </Button>
        </div>
      </div>
    </section>
  );
}
