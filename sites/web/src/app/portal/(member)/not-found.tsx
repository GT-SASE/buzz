import type { Metadata } from "next";
import Link from "next/link";

import { pageTitle } from "~/app/portal/_components/styles";
import { SaseDino } from "~/components/site";
import { Button } from "~/components/ui/button";

export const metadata: Metadata = {
  title: "Page not found",
};

/**
 * The portal's own 404. Without it a bad event or member id — a deleted event
 * still open in a tab, a mistyped roster link — falls through to the marketing
 * 404, which drops an officer out of the portal chrome and offers them the
 * public calendar rather than a way back to their tools.
 */
export default function PortalNotFound() {
  return (
    <section className="mx-auto max-w-lg px-5 py-16 sm:px-6">
      <SaseDino className="mb-5 h-20" />
      <h1 className={pageTitle}>Page not found.</h1>
      <div className="mt-6 flex flex-col gap-3 sm:flex-row sm:flex-wrap">
        <Button asChild className="min-h-11 w-full sm:w-auto">
          <Link href="/portal">Back to your card</Link>
        </Button>
        <Button
          asChild
          variant="outline"
          className="active:bg-dino-pale min-h-11 w-full sm:w-auto"
        >
          <Link href="/portal/check-in">Check in</Link>
        </Button>
      </div>
    </section>
  );
}
