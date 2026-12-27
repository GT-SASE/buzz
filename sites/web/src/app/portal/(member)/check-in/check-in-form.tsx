"use client";

import { EventService } from "@buzz/contract/gen/buzz/v1/event_pb";
import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { CameraOffIcon, OctagonXIcon } from "lucide-react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useState, useSyncExternalStore } from "react";
import { toast } from "sonner";

import { checkInAction, display } from "~/app/portal/_components/styles";
import { formatEventTime } from "~/app/portal/_lib/format";
import { checkInPath, signInPath } from "~/app/portal/_lib/paths";
import { Alert, AlertDescription, AlertTitle } from "~/components/ui/alert";
import { Button } from "~/components/ui/button";
import { Spinner } from "~/components/ui/spinner";
import { site } from "~/data/site";
import { focusIfLost } from "~/lib/focus";
import { cn } from "~/lib/utils";
import {
  errorText,
  isAlreadyDone,
  isOffline,
  isUnauthenticated,
} from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";
import { peekedEvent } from "~/rpc/events";
import { Scanner, codeFromScan } from "./scanner";

/** The one visible title of each step; the page's `h1` is read out only. */
const stepTitle = cn(display, "text-[1.75rem] leading-tight");

/** A wait, with what it is for. */
function Waiting({
  note,
  ...props
}: React.ComponentProps<"div"> & { note: string }) {
  return (
    <div
      role="status"
      className="grid justify-items-center gap-4 py-14 text-center outline-none"
      {...props}
    >
      <Spinner className="text-navy-deep size-8" />
      <p className="text-ink-muted text-body-sm">{note}</p>
    </div>
  );
}

function CardLink() {
  return (
    <div className="mt-6 flex justify-center">
      <Button
        asChild
        size="lg"
        className="h-auto min-h-12 w-full px-8 sm:w-auto"
      >
        <Link href="/portal">See your card</Link>
      </Button>
    </div>
  );
}

function codeFromHash() {
  if (typeof window === "undefined") return "";
  return (
    codeFromScan(
      `${window.location.origin}${window.location.pathname}${window.location.hash}`,
    ) ?? ""
  );
}

const noSubscribe = () => () => undefined;

/** Go opens check-in this long before the start. */
const OPENS_BEFORE_MS = 2 * 60 * 60 * 1000;

/** Drops `?code=` and `#code=` so a refresh or a shared link cannot re-use it. */
function clearCodeFromUrl() {
  window.history.replaceState(null, "", window.location.pathname);
}

export function CheckInForm({ initialCode }: { initialCode: string }) {
  const router = useRouter();
  const invalidate = useInvalidate();

  /**
   * The server cannot see `#code=`, so nothing below renders until the browser
   * can read it: otherwise hydration mismatches and the scanner flashes (and
   * asks for the camera) before the confirm step replaces it.
   */
  const hydrated = useSyncExternalStore(
    noSubscribe,
    () => true,
    () => false,
  );
  const hashCode = useSyncExternalStore(noSubscribe, codeFromHash, () => "");
  const [dismissed, setDismissed] = useState(false);
  const peek = useQuery(
    EventService.method.peek,
    { code: (hashCode || initialCode).toUpperCase() },
    {
      enabled: hydrated && !dismissed && !!(hashCode || initialCode),
      retry: false,
      select: peekedEvent,
    },
  );
  /** Set when a QR arrives in the URL, which needs a tap before it fires. */
  const confirm = dismissed ? "" : (hashCode || initialCode).toUpperCase();
  const dismiss = () => {
    clearCodeFromUrl();
    setDismissed(true);
  };
  /** Why the camera is not on screen, when it could not be started. */
  const [cameraNote, setCameraNote] = useState<string | null>(null);

  // A `?code=` is already in `initialCode`, so it can leave the address bar
  // now. A `#code=` is read from the URL itself and goes when it is used.
  useEffect(() => {
    if (!window.location.search.includes("code=")) return;
    window.history.replaceState(
      null,
      "",
      window.location.pathname + window.location.hash,
    );
  }, []);

  // The dashboard is server-rendered, so both the query cache and the RSC
  // payload have to be told the totals moved.
  const refreshTotals = async () => {
    await invalidate(
      EventService.method.home,
      EventService.method.myStats,
      EventService.method.myEvents,
      EventService.method.upcoming,
      MemberService.method.leaderboard,
    );
    router.refresh();
  };

  const checkIn = useMutation(EventService.method.checkIn, {
    // No toast: the screen this turns into says it, and takes the focus.
    onSuccess: refreshTotals,
    onError: (error, variables) => {
      if (isUnauthenticated(error)) {
        router.push(signInPath(checkInPath(variables.code)));
        return;
      }
      // An earlier try may have gone through with its answer lost.
      if (isAlreadyDone(error)) return refreshTotals();
      toast.error("Not checked in", { description: errorText(error) });
    },
  });

  const submit = (code: string) => {
    if (checkIn.isPending) return;
    clearCodeFromUrl();
    checkIn.mutate({ code });
  };

  if (!hydrated) return <Waiting note="Loading check-in." />;

  if (checkIn.data) {
    const { eventTitle, pointsEarned, totalPoints, totalEvents } = checkIn.data;

    return (
      <div>
        <Alert
          ref={focusIfLost}
          tabIndex={-1}
          role="status"
          className="border-navy-deep bg-dino-pale text-navy-deep border-2 px-5 py-10 text-center outline-none sm:px-6"
        >
          <AlertTitle className="text-base font-extrabold">
            Checked in
          </AlertTitle>
          <AlertDescription className="text-navy-deep justify-items-center">
            <p
              className={cn(
                display,
                "mt-4 text-[clamp(5rem,30vw,8rem)] leading-none",
              )}
            >
              +{pointsEarned}
            </p>
            <p className="mt-6 text-xl font-extrabold">{eventTitle}</p>
            <p className="text-ink-muted mt-3">
              {totalPoints} points across {totalEvents}{" "}
              {totalEvents === 1 ? "event" : "events"}.
            </p>
          </AlertDescription>
        </Alert>

        <CardLink />
      </div>
    );
  }

  // The camera is released the moment a QR is read, so this replaces the
  // viewfinder rather than sitting under it.
  if (checkIn.isPending) {
    return (
      <Waiting ref={focusIfLost} tabIndex={-1} note="Checking you in..." />
    );
  }

  if (isUnauthenticated(checkIn.error)) {
    return <Waiting note="Signing you back in..." />;
  }

  if (isAlreadyDone(checkIn.error)) {
    return (
      <div>
        <Alert
          ref={focusIfLost}
          tabIndex={-1}
          role="status"
          className="border-navy-deep bg-dino-pale text-navy-deep border-2 px-5 py-10 text-center outline-none sm:px-6"
        >
          <AlertTitle className="text-xl font-extrabold">
            Already checked in
          </AlertTitle>
        </Alert>
        <CardLink />
      </div>
    );
  }

  if (checkIn.error) {
    const { code } = checkIn.variables;
    const resend = code && isOffline(checkIn.error) ? code : null;
    return (
      <div>
        <Alert variant="destructive" className="border-2 bg-white">
          <OctagonXIcon />
          <AlertTitle>Not checked in</AlertTitle>
          <AlertDescription>
            <p>{errorText(checkIn.error)}</p>
          </AlertDescription>
        </Alert>

        {resend && (
          <Button
            ref={focusIfLost}
            size="lg"
            onClick={() => submit(resend)}
            className={cn(checkInAction, "mt-5")}
          >
            Try again
          </Button>
        )}
        <Button
          ref={resend ? undefined : focusIfLost}
          size="lg"
          variant={resend ? "outline" : "default"}
          onClick={() => {
            dismiss();
            checkIn.reset();
          }}
          className={
            resend
              ? "border-navy text-navy mt-3 min-h-11 w-full"
              : cn(checkInAction, "mt-5")
          }
        >
          Scan again
        </Button>

        <p className="text-ink-muted text-body-sm mt-6 text-center">
          Still not working? Ask an officer to add you.
        </p>
      </div>
    );
  }

  // Arrived from the phone's own camera. One tap rather than an automatic
  // submit, because a link preview or a prefetch must never check anyone in.
  if (confirm) {
    const event = peek.data;
    const closed = event?.checkInOpen === false;
    // As of when Go answered, which is when it judged the window too. Check-in
    // may also be switched off, so this promises no opening time.
    const early =
      closed && event.startsAt.getTime() - peek.dataUpdatedAt > OPENS_BEFORE_MS;
    return (
      <div className="border-navy-deep border-2 p-5">
        <h2 className={stepTitle}>
          {event ? `Check in to ${event.title}?` : "Check in to this event?"}
        </h2>
        {event && (
          <p className="text-ink-muted text-body-sm mt-2">
            {formatEventTime(event.startsAt)}
            {event.location ? ` · ${event.location}` : ""}
            {event.pointsValue > 0 && (
              <>
                {" · "}
                <span className="text-navy-deep font-extrabold whitespace-nowrap">
                  +{event.pointsValue} pts
                </span>
              </>
            )}
          </p>
        )}

        <div className="mt-5">
          {closed ? (
            <p className="text-destructive text-body-sm font-medium">
              {early
                ? "Check-in for this event is not open."
                : "Check-in for this event is closed."}
            </p>
          ) : (
            <Button
              size="lg"
              onClick={() => submit(confirm)}
              className={checkInAction}
            >
              Check in
            </Button>
          )}
        </div>

        <div className="mt-4 flex justify-center">
          <Button
            variant="ghost"
            onClick={dismiss}
            className="text-ink-muted hover:text-navy-deep text-body-sm min-h-11"
          >
            Scan a different QR
          </Button>
        </div>
      </div>
    );
  }

  if (cameraNote) {
    return (
      <div>
        <h2 className={stepTitle}>Camera is off</h2>
        <Alert variant="destructive" className="mt-4 border-2 bg-white">
          <CameraOffIcon />
          <AlertDescription>
            <p>{cameraNote}</p>
          </AlertDescription>
        </Alert>

        <p className="text-ink-muted text-body-sm mt-5">
          Scan the QR with your phone&rsquo;s own camera, ask an officer to add
          you, or email{" "}
          <a
            href={`mailto:${site.email}`}
            className="text-navy-deep py-3 underline"
          >
            {site.email}
          </a>
          .
        </p>

        <Button
          variant="outline"
          onClick={() => setCameraNote(null)}
          className="border-navy text-navy mt-5 min-h-11 w-full"
        >
          Try the camera again
        </Button>
      </div>
    );
  }

  return (
    <div>
      <h2 className={cn(stepTitle, "mb-4")}>Scan the QR code</h2>
      <Scanner onDetect={submit} onUnavailable={setCameraNote} />
    </div>
  );
}
