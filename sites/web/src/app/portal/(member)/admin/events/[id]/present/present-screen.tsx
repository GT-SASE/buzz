"use client";

import { EventService } from "@buzz/contract/gen/buzz/v1/event_pb";
import { useQuery } from "@connectrpc/connect-query";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect } from "react";

import { RotatingCheckInQr } from "~/app/portal/_components/rotating-check-in-qr";
import { formatEventTime } from "~/app/portal/_lib/format";
import { Badge } from "~/components/ui/badge";
import { cn } from "~/lib/utils";
import { doorIsShut, eventDetail, projectorInput } from "~/rpc/events";

/** How often the wall asks while the door is open, or about to be. */
const WALL_POLL_MS = 10_000;
/**
 * How often it asks once the door is shut. Not never: an officer reopens a door
 * (switches check-in on, restores an archived event) from their own device, and
 * the wall learns that only by asking. A minute costs a sixth of the open
 * door's requests, and a reopened door shows its QR within it.
 */
const SHUT_POLL_MS = 60_000;

export function PresentScreen({ eventId }: { eventId: string }) {
  const router = useRouter();
  const eventPath = `/portal/admin/events/${eventId}`;

  // Nobody touches a projector for the length of a GBM, which is precisely what
  // a screen blank waits for — and a slept screen takes the door down with it.
  // Re-requested on `visibilitychange` because the browser drops the lock
  // whenever the tab is hidden and does not hand it back on its own.
  useEffect(() => {
    if (!("wakeLock" in navigator)) return;

    let sentinel: WakeLockSentinel | null = null;
    let cancelled = false;

    const acquire = async () => {
      if (cancelled || document.visibilityState !== "visible") return;
      try {
        sentinel = await navigator.wakeLock.request("screen");
      } catch {
        // Refused by the platform or the battery state. The wall still shows
        // the QR; it just dims on the usual timer.
      }
    };

    const reacquire = () => void acquire();

    void acquire();
    document.addEventListener("visibilitychange", reacquire);

    return () => {
      cancelled = true;
      document.removeEventListener("visibilitychange", reacquire);
      void sentinel?.release().catch(() => undefined);
    };
  }, []);

  // Escape is the way out of every other full-screen thing on a computer, and
  // the officer at the lectern is driving with a clicker, not a mouse.
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") router.push(eventPath);
    };

    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [router, eventPath]);

  // Polled: the count on the wall is the only feedback an officer gets that the
  // door is working, and a stale zero looks like a broken QR. The wall reads
  // the count, not the names, so it asks for the smallest door-list page. A
  // door that is not open yet is asked at the fast rate, so its QR appears
  // within a poll of opening; a shut one is asked slowly (see SHUT_POLL_MS).
  // Before the first answer it asks at the fast rate too, so a failed first
  // load heals.
  const detail = useQuery(
    EventService.method.getById,
    projectorInput(eventId),
    {
      refetchInterval: ({ state: { data } }) =>
        data && doorIsShut(data) ? SHUT_POLL_MS : WALL_POLL_MS,
      select: eventDetail,
    },
  );

  const event = detail.data?.event;

  // The same facts `event.checkIn` tests, so the wall cannot advertise a QR
  // the door would refuse.
  const open =
    event?.archivedAt === null &&
    event.checkInEnabled &&
    detail.data?.isPast === false &&
    detail.data.notYetOpen === false;

  const closed = detail.data !== undefined && !open;
  // Null when an officer shut it: the heading above already says closed.
  const why = event?.archivedAt
    ? "This event is archived."
    : detail.data?.notYetOpen && event?.checkInEnabled
      ? `The QR appears here at ${formatEventTime(detail.data.opensAt)}.`
      : detail.data?.isPast
        ? "Check-in closes 24 hours after the start."
        : null;

  return (
    // A nested layout renders inside its parents, so covering the viewport is
    // the only way to be rid of the site header and the portal sidebar.
    <div className="bg-navy-deep fixed inset-0 z-50 flex flex-col overflow-hidden px-8 py-5 sm:px-12">
      <header className="relative flex shrink-0 flex-wrap items-center justify-between gap-x-8 gap-y-3">
        <h1
          className={cn(
            "font-display min-w-0 font-bold break-words text-white landscape:flex-1",
            // A long title is smaller, so all of it fits above the QR.
            (event?.title.length ?? 0) > 40
              ? "text-[clamp(1.25rem,min(3.2vw,6vh),4rem)] leading-[0.95]"
              : "text-[clamp(1.75rem,min(5vw,8vh),6rem)] leading-[0.9]",
          )}
        >
          {event?.title ?? "Loading"}
        </h1>
        {detail.data && (
          <Badge className="text-navy-deep rounded border-transparent bg-white px-5 py-1.5 text-[clamp(1.125rem,1.9vw,2.25rem)] leading-none font-extrabold tabular-nums">
            {`${detail.data.rosterTotal} checked in`}
          </Badge>
        )}
      </header>

      <div className="relative flex min-h-0 flex-1 flex-col items-stretch justify-center">
        {closed ? (
          <div className="text-center">
            <p className="font-display text-[clamp(2.5rem,7vw,7rem)] leading-[0.9] font-bold text-white">
              {detail.data?.notYetOpen && event?.checkInEnabled
                ? "Check-in opens soon"
                : "Check-in is closed"}
            </p>
            {why && (
              <p className="mt-8 text-[clamp(1.125rem,1.8vw,2rem)] font-semibold text-white">
                {why}
              </p>
            )}
          </div>
        ) : event ? (
          // Side by side when the screen is wider than tall: stacked, the QR
          // at its full size covers the title and this text on a 720p wall.
          <div className="flex h-full min-h-0 w-full flex-col items-center justify-center gap-4 sm:gap-5 landscape:flex-row landscape:gap-10">
            <div className="flex min-h-0 w-full flex-1 items-center justify-center portrait:[container-type:size] landscape:w-auto landscape:flex-none landscape:self-stretch">
              <RotatingCheckInQr
                eventId={event.id}
                showCode
                codeClassName="text-[clamp(1rem,2vw,1.75rem)] text-white"
                statusClassName="text-[clamp(1.125rem,2.2vw,2.25rem)]"
                // Upright, it takes the room the title and text leave, less the
                // typed code: Safari gives `h-full` no limit in this column.
                className="aspect-square rounded bg-white p-5 sm:p-8 portrait:w-[min(100cqw,100cqh-3.5rem,40rem)] landscape:h-full landscape:max-h-[min(66vh,40rem)] landscape:w-auto landscape:max-w-full"
              />
            </div>
            <div className="shrink-0 text-center landscape:max-w-[30vw] landscape:text-left">
              <p className="text-[clamp(1rem,3vw,3.5rem)] leading-tight font-black text-white">
                Scan to check in
              </p>
            </div>
          </div>
        ) : null}
      </div>

      <footer className="relative flex shrink-0 items-center justify-end landscape:absolute landscape:right-6 landscape:bottom-1">
        <Link
          href={eventPath}
          className="text-body-sm inline-flex min-h-11 items-center font-bold text-white/80 underline-offset-4 transition hover:text-white hover:underline"
        >
          Leave the projector view
          <span className="ml-2 hidden font-normal text-white/70 sm:inline">
            (Esc)
          </span>
        </Link>
      </footer>
    </div>
  );
}
