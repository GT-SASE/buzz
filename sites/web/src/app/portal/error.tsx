"use client";

import { useEffect } from "react";

import {
  errorButtonOutline,
  errorButtonPrimary,
} from "~/components/site/error-alert";
import { pageTitle } from "~/app/portal/_components/styles";

/**
 * Portal shell boundary. Plain markup on purpose: every public page prefetches
 * the sign-in route, and this file is part of its JS. See error-alert.tsx.
 */
export default function PortalShellError({
  error,
  reset,
}: {
  error: Error & { digest?: string };
  reset: () => void;
}) {
  useEffect(() => {
    console.error("Portal shell render failed:", error);
  }, [error]);

  return (
    <main
      id="content"
      tabIndex={-1}
      className="flex min-h-[60vh] flex-1 items-center px-5 py-20 focus:shadow-none focus:outline-none sm:px-6"
    >
      <div role="alert" className="mx-auto flex w-full max-w-lg flex-col gap-6">
        <h1 className={pageTitle}>This page could not load.</h1>

        <div className="flex flex-col items-start gap-6">
          <div className="flex w-full flex-col gap-3 sm:flex-row sm:flex-wrap">
            <button
              type="button"
              onClick={reset}
              className={errorButtonPrimary}
            >
              Try again
            </button>
            {/* react-doctor-disable-next-line react-doctor/nextjs-no-a-element -- full reload on purpose: the tree that threw is discarded */}
            <a href="/" className={errorButtonOutline}>
              Back to the site
            </a>
          </div>

          {error.digest && (
            <p className="text-ink-muted font-mono text-xs">
              Reference {error.digest}
            </p>
          )}
        </div>
      </div>
    </main>
  );
}
