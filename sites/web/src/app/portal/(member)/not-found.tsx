import type { Metadata } from "next";
import Link from "next/link";

import { SaseDino } from "~/components/site";
import { Button } from "~/components/ui/button";
import {
  Card,
  CardContent,
  CardFooter,
  CardHeader,
} from "~/components/ui/card";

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
    <section className="bg-cream flex min-h-[60vh] items-center px-5 py-20 sm:px-6">
      <Card className="border-hairline bg-paper mx-auto w-full max-w-lg rounded-lg">
        <CardHeader>
          <SaseDino className="mb-5 h-20" />
          <p className="text-eyebrow tracking-masthead text-gold-ink font-semibold uppercase">
            404
          </p>
          <h1 className="font-display text-navy text-h2 mt-3 font-bold tracking-tight text-balance">
            That page is not in the portal.
          </h1>
        </CardHeader>

        <CardContent>
          <p className="text-ink-muted text-body-sm leading-relaxed">
            The event or member may have been removed, or the link may be out of
            date. Nothing has happened to your points or your attendance.
          </p>
        </CardContent>

        <CardFooter className="flex flex-col gap-3 sm:flex-row sm:flex-wrap">
          <Button
            asChild
            className="bg-gold-bright text-navy hover:bg-gold active:bg-gold min-h-11 w-full rounded-md font-semibold active:scale-[0.98] motion-reduce:transform-none sm:w-auto"
          >
            <Link href="/portal">Back to your card</Link>
          </Button>
          <Button
            asChild
            variant="outline"
            className="border-hairline text-navy hover:bg-cream active:bg-sand/60 min-h-11 w-full rounded-md font-semibold sm:w-auto"
          >
            <Link href="/portal/check-in">Check in</Link>
          </Button>
        </CardFooter>
      </Card>
    </section>
  );
}
