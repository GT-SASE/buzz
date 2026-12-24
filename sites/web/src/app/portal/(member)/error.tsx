"use client";

import { TriangleAlert } from "lucide-react";
import { useEffect } from "react";

import { pageTitle } from "~/app/portal/_components/styles";
import { Alert, AlertDescription, AlertTitle } from "~/components/ui/alert";
import { Button } from "~/components/ui/button";
import {
  Card,
  CardContent,
  CardFooter,
  CardHeader,
} from "~/components/ui/card";

/**
 * The message stays generic on purpose: `error.message` from a server component
 * is redacted in production, and a raw Postgres error tells a member nothing.
 */
export default function PortalError({
  error,
  reset,
}: {
  error: Error & { digest?: string };
  reset: () => void;
}) {
  useEffect(() => {
    console.error("Portal render failed:", error);
  }, [error]);

  return (
    <section className="bg-dino-pale flex min-h-[60vh] items-center px-5 py-20 sm:px-6">
      <Card className="mx-auto w-full max-w-lg shadow-[6px_6px_0_var(--navy-deep)]">
        <CardHeader className="@container">
          <h1 className={pageTitle}>The portal could not load.</h1>
        </CardHeader>

        <CardContent>
          <Alert variant="destructive" className="border-2">
            <TriangleAlert />
            <AlertTitle>Something went wrong</AlertTitle>
            <AlertDescription>
              <p>
                This is usually temporary. Your points and attendance are stored
                on the server, so nothing has been lost.
              </p>
            </AlertDescription>
          </Alert>
        </CardContent>

        <CardFooter className="flex-col items-start gap-6">
          <div className="flex w-full flex-col gap-3 sm:flex-row sm:flex-wrap">
            <Button
              type="button"
              onClick={reset}
              className="min-h-11 w-full sm:w-auto"
            >
              Try again
            </Button>
            <Button
              asChild
              variant="outline"
              className="active:bg-dino-pale min-h-11 w-full sm:w-auto"
            >
              {/* A real navigation, not a soft one: the tree that threw is discarded. */}
              {/* react-doctor-disable-next-line react-doctor/nextjs-no-a-element -- full reload on purpose, see above */}
              <a href="/">Back to the site</a>
            </Button>
          </div>

          {/* What an officer quotes when asking someone to check the logs. */}
          {error.digest && (
            <p className="text-ink-muted font-mono text-xs">
              Reference {error.digest}
            </p>
          )}
        </CardFooter>
      </Card>
    </section>
  );
}
