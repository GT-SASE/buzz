"use client";

import { EventService } from "@buzz/contract/gen/buzz/v1/event_pb";
import { useQuery } from "@connectrpc/connect-query";

import { CheckInQr } from "~/app/portal/_components/check-in-qr";
import { Skeleton } from "~/components/ui/skeleton";
import { cn } from "~/lib/utils";

/** "ABCD2345EFGH6789" as "ABCD 2345 EFGH 6789", for reading aloud and typing. */
function groupCode(code: string) {
  return code.replace(/(.{4})(?=.)/g, "$1 ");
}

/**
 * Failed tries in a row before the QR says it cannot load. The query retries
 * for good, so it never settles into `isError`, and the count of the current
 * fetch is the only signal there is. Three is past a single dropped request
 * (back-off waits a second, then two, so the third failure lands about three
 * seconds in) and soon enough that an officer is not left watching a grey
 * square.
 */
const FAILURES_BEFORE_NOTICE = 3;

/**
 * The event's check-in QR. The code comes from the server (it is signed with a
 * secret the browser never sees) and stays the same until an officer revokes
 * it, so it is asked for again every ten seconds (not in a hidden tab): a revoke
 * on another device replaces the QR on the projector. While there is no code to show it says so, in one status
 * region that stays mounted from the first render, so a screen reader that
 * announces changes to a region (and not a region that arrives with its text)
 * reads the notice: a labelled placeholder to begin with, then "No connection"
 * when the browser is offline, or that the load keeps failing.
 */
export function RotatingCheckInQr({
  eventId,
  className,
  showCode = false,
  codeClassName,
  statusClassName,
}: {
  eventId: string;
  className?: string;
  /** Also print the code, for a member who cannot scan. */
  showCode?: boolean;
  codeClassName?: string;
  /** The size of the notice that the code could not be loaded. */
  statusClassName?: string;
}) {
  const { data, failureCount, fetchStatus } = useQuery(
    EventService.method.presentCode,
    { id: eventId },
    { refetchInterval: 10_000, refetchOnWindowFocus: true, retry: true },
  );

  // A code already on screen stays while a refresh fails: it is valid until an
  // officer revokes it, and a QR that vanished on one dropped request would take
  // the door down with it.
  if (!data) {
    // Offline, React Query waits before the first try, so no try has failed and
    // the count stays at 0: `paused` is how that shows. It comes first because
    // it is the cause of any failures that came before it.
    const notice =
      fetchStatus === "paused"
        ? "No connection. Retrying…"
        : failureCount >= FAILURES_BEFORE_NOTICE
          ? "Could not load the check-in code. Retrying…"
          : null;
    return (
      <div
        role="status"
        className={cn("aspect-square bg-white p-4", className)}
      >
        {notice ? (
          <p
            className={cn(
              "text-navy-deep flex size-full items-center justify-center text-center text-sm font-semibold",
              statusClassName,
            )}
          >
            {notice}
          </p>
        ) : (
          <Skeleton
            role="img"
            aria-label="Loading the check-in code"
            className="bg-navy/10 size-full rounded-none"
          />
        )}
      </div>
    );
  }

  return (
    <div className="flex flex-col items-center gap-3">
      <CheckInQr code={data.code} className={className} />
      {showCode && (
        <p
          className={cn(
            "font-mono text-lg font-semibold tracking-widest tabular-nums",
            codeClassName,
          )}
        >
          <span className="sr-only">Code to type: </span>
          {groupCode(data.code)}
        </p>
      )}
    </div>
  );
}
