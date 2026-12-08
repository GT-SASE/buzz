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
 * The event's check-in QR. The code comes from the server (it is signed with a
 * secret the browser never sees) and is static: it stays the same until an
 * officer revokes it.
 */
export function RotatingCheckInQr({
  eventId,
  className,
  showCode = false,
  codeClassName,
}: {
  eventId: string;
  className?: string;
  /** Also print the code, for a member who cannot scan. */
  showCode?: boolean;
  codeClassName?: string;
}) {
  const { data } = useQuery(
    EventService.method.presentCode,
    { id: eventId },
    { refetchOnWindowFocus: true, retry: true },
  );

  if (!data) {
    return (
      <Skeleton
        className={cn("aspect-square rounded-none bg-white/10", className)}
      />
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
