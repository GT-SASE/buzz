"use client";

import { EventService } from "@buzz/contract/gen/buzz/v1/event_pb";
import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { CameraOffIcon, OctagonXIcon } from "lucide-react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useState, useSyncExternalStore } from "react";
import { toast } from "sonner";

import { checkInAction, kicker } from "~/app/portal/_components/styles";
import { formatEventTime } from "~/app/portal/_lib/format";
import { checkInPath, signInPath } from "~/app/portal/_lib/paths";
import { Alert, AlertDescription, AlertTitle } from "~/components/ui/alert";
import { Button } from "~/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "~/components/ui/card";
import { Spinner } from "~/components/ui/spinner";
import { site } from "~/data/site";
import { focusIfLost } from "~/lib/focus";
import { cn } from "~/lib/utils";
import { errorText, isUnauthenticated } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";
import { peekedEvent } from "~/rpc/events";
import { Scanner, codeFromScan } from "./scanner";

function codeFromHash() {
  if (typeof window === "undefined") return "";
  return (
    codeFromScan(
      `${window.location.origin}${window.location.pathname}${window.location.hash}`,
    ) ?? ""
  );
}

const noSubscribe = () => () => undefined;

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
   * asks for the camera) before the "QR scanned" card replaces it.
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

  const checkIn = useMutation(EventService.method.checkIn, {
    onSuccess: async (result) => {
      toast.success("Checked in", {
        description: `${result.eventTitle}, +${result.pointsEarned} points`,
      });
      // The dashboard is server-rendered, so both the query cache and the RSC
      // payload have to be told the totals moved.
      await invalidate(
        EventService.method.home,
        EventService.method.myStats,
        EventService.method.myEvents,
        EventService.method.upcoming,
        MemberService.method.leaderboard,
      );
      router.refresh();
    },
    onError: (error, variables) => {
      if (isUnauthenticated(error)) {
        router.push(signInPath(checkInPath(variables.code)));
        return;
      }
      toast.error("Not checked in", { description: errorText(error) });
    },
  });

  const submit = (code: string) => {
    if (checkIn.isPending) return;
    clearCodeFromUrl();
    checkIn.mutate({ code });
  };

  if (!hydrated) {
    return (
      <Card>
        <CardContent
          role="status"
          className="grid justify-items-center gap-4 py-14 text-center"
        >
          <Spinner className="text-navy-deep size-8" />
          <p className="text-ink-muted text-body-sm">Loading check-in.</p>
        </CardContent>
      </Card>
    );
  }

  if (checkIn.data) {
    const { eventTitle, pointsEarned, totalPoints, totalEvents } = checkIn.data;

    return (
      <div>
        <Alert
          ref={focusIfLost}
          tabIndex={-1}
          role="status"
          className="bg-navy-deep relative overflow-hidden border-2 px-5 py-10 text-center text-white outline-none sm:px-6"
        >
          <AlertTitle className="text-body-sm text-gold-bright relative font-bold">
            Checked in
          </AlertTitle>
          <AlertDescription className="relative justify-items-center text-white">
            <p className="font-poster text-gold-bright mt-4 text-[clamp(5rem,30vw,8rem)] leading-none tabular-nums">
              +{pointsEarned}
            </p>
            <p className="mt-6 text-xl font-extrabold text-white">
              {eventTitle}
            </p>
            <p className="mt-3 text-white/70">
              {totalPoints} points across {totalEvents}{" "}
              {totalEvents === 1 ? "event" : "events"}.
            </p>
          </AlertDescription>
        </Alert>

        <div className="mt-6 flex justify-center">
          <Button
            asChild
            size="lg"
            className="h-auto min-h-12 w-full px-8 sm:w-auto"
          >
            <Link href="/portal">See your card</Link>
          </Button>
        </div>
      </div>
    );
  }

  // The camera is released the moment a QR is read, so this replaces the
  // viewfinder rather than sitting under it.
  if (checkIn.isPending) {
    return (
      <Card>
        <CardContent
          ref={focusIfLost}
          tabIndex={-1}
          role="status"
          className="grid justify-items-center gap-4 py-14 text-center outline-none"
        >
          <Spinner className="text-navy-deep size-8" />
          <p className="text-ink-muted text-body-sm">Checking you in...</p>
        </CardContent>
      </Card>
    );
  }

  if (isUnauthenticated(checkIn.error)) {
    return (
      <Card>
        <CardContent
          role="status"
          className="grid justify-items-center gap-4 py-14 text-center"
        >
          <Spinner className="text-navy-deep size-8" />
          <p className="text-ink-muted text-body-sm">Signing you back in...</p>
        </CardContent>
      </Card>
    );
  }

  if (checkIn.error) {
    return (
      <div>
        <Alert variant="destructive" className="border-2 bg-white">
          <OctagonXIcon />
          <AlertTitle>Not checked in</AlertTitle>
          <AlertDescription>
            <p>{errorText(checkIn.error)}</p>
          </AlertDescription>
        </Alert>

        <Button
          ref={focusIfLost}
          size="lg"
          onClick={() => {
            dismiss();
            checkIn.reset();
          }}
          className={cn(checkInAction, "mt-5")}
        >
          Scan again
        </Button>

        <p className="text-ink-muted text-body-sm mt-6 text-center">
          Ask an officer to add you if it will not go through.
        </p>
      </div>
    );
  }

  // Arrived from the phone's own camera. One tap rather than an automatic
  // submit, because a link preview or a prefetch must never check anyone in.
  if (confirm) {
    const event = peek.data;
    const closed = event?.checkInOpen === false;
    return (
      <Card>
        <CardHeader>
          <p className={kicker}>QR scanned</p>
          <CardTitle className="text-navy-deep text-h3 mt-2 leading-tight font-extrabold">
            <h2>
              {event
                ? `Check in to ${event.title}?`
                : "Check in to this event?"}
            </h2>
          </CardTitle>
          {event && (
            <p className="text-ink-muted text-body-sm mt-2">
              {formatEventTime(event.startsAt)}
              {event.location ? ` · ${event.location}` : ""}
              {event.pointsValue > 0 && (
                <>
                  {" · "}
                  <span className="text-gold-ink font-extrabold whitespace-nowrap">
                    +{event.pointsValue} pts
                  </span>
                </>
              )}
            </p>
          )}
        </CardHeader>

        <CardContent>
          {closed ? (
            <p className="text-destructive text-body-sm font-medium">
              Check-in for this event is closed.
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

          <div className="mt-6 flex justify-center">
            <Button
              variant="ghost"
              onClick={dismiss}
              className="text-ink-muted hover:text-navy-deep text-body-sm min-h-11"
            >
              Scan a different QR
            </Button>
          </div>
        </CardContent>
      </Card>
    );
  }

  if (cameraNote) {
    return (
      <Card>
        <CardHeader>
          <p className={kicker}>Check in</p>
          <CardTitle className="text-navy-deep text-h3 mt-2 font-extrabold">
            <h2>Camera is off.</h2>
          </CardTitle>
        </CardHeader>
        <CardContent>
          <Alert variant="destructive" className="border-2 bg-white">
            <CameraOffIcon />
            <AlertTitle>The scanner cannot start</AlertTitle>
            <AlertDescription>
              <p>{cameraNote}</p>
            </AlertDescription>
          </Alert>

          <p className="text-ink-muted text-body-sm mt-6">
            Point your phone&rsquo;s own camera at the QR on the screen. It
            opens this page ready to check in. Otherwise ask an officer to add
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
            className="mt-6 min-h-11 w-full"
          >
            Try the camera again
          </Button>
        </CardContent>
      </Card>
    );
  }

  return (
    <Card>
      <CardHeader>
        <p className={kicker}>Check in</p>
        <CardTitle className="text-navy-deep text-h3 mt-2 font-extrabold">
          <h2>Scan the QR code.</h2>
        </CardTitle>
        <CardDescription className="text-ink-muted text-body-sm">
          It is on the screen at the front of the room. Pinch the camera to zoom
          if you are far back.
        </CardDescription>
      </CardHeader>

      <CardContent>
        <Scanner onDetect={submit} onUnavailable={setCameraNote} />
      </CardContent>
    </Card>
  );
}
