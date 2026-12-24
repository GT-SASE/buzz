"use client";

import { ChapterService } from "@buzz/contract/gen/buzz/v1/chapter_pb";
import { EventService } from "@buzz/contract/gen/buzz/v1/event_pb";
import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";
import {
  callUnaryMethod,
  useMutation,
  useQuery,
  useTransport,
} from "@connectrpc/connect-query";
import Link from "next/link";
import { useState } from "react";
import { toast } from "sonner";

import { QueryError } from "~/app/portal/_components/query-error";
import { RotatingCheckInQr } from "~/app/portal/_components/rotating-check-in-qr";
import { EmptyState } from "~/app/portal/_components/portal-ui";
import { downloadCsv, toCsv } from "~/app/portal/_lib/csv";
import { formatEventTime } from "~/app/portal/_lib/format";
import { formatClock } from "~/lib/event-time";
import { kicker } from "~/app/portal/_components/styles";
import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import { Alert, AlertDescription } from "~/components/ui/alert";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "~/components/ui/card";
import { Input } from "~/components/ui/input";
import { Label } from "~/components/ui/label";
import { Skeleton } from "~/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";
import { cn } from "~/lib/utils";
import {
  dateOf,
  doorIsShut,
  eventDetail,
  exportRows,
  type RosterRow,
} from "~/rpc/events";
import { errorText } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";

type DoorState = "open" | "scheduled" | "closed" | "archived";

const columnHeading = "h-auto py-3";

/**
 * The door, as a state rather than a sentence. A filled disc and a hollow one
 * differ without relying on colour.
 */
function CheckInStatus({
  state,
  opensAt,
}: {
  state: DoorState;
  opensAt: Date;
}) {
  const open = state === "open";

  return (
    <Badge
      variant="outline"
      className={cn(
        "text-body-sm gap-2.5 px-4 py-1.5 font-bold",
        open && "bg-gold-bright/15 text-gold-ink border-gold-bright/45",
      )}
    >
      <span
        aria-hidden="true"
        className={cn(
          "size-2.5 rounded-full",
          open ? "bg-gold-bright" : "border-ink-muted border",
        )}
      />
      {open
        ? "Check-in open"
        : state === "scheduled"
          ? `Opens ${formatEventTime(opensAt)}`
          : state === "archived"
            ? "Archived"
            : "Check-in closed"}
    </Badge>
  );
}

function RemoveCheckIn({
  name,
  points,
  removing,
  onRemove,
}: {
  name: string;
  points: number;
  removing: boolean;
  onRemove: () => void;
}) {
  return (
    <ConfirmDialog
      title={<>Remove {name}?</>}
      body={
        <>Their check-in and the {points} points it earned are taken back.</>
      }
      action="Yes, remove"
      danger
      onConfirm={onRemove}
    >
      <Button
        variant="ghost"
        disabled={removing}
        aria-label={`Remove ${name}'s check-in`}
        className="text-ink-muted hover:text-destructive text-body-sm min-h-11"
      >
        Remove
      </Button>
    </ConfirmDialog>
  );
}

function RosterRows({
  rows,
  onRemove,
  removing,
}: {
  rows: RosterRow[];
  onRemove: (userId: string) => void;
  removing: boolean;
}) {
  return (
    <>
      {rows.map((row) => (
        <TableRow key={row.userId} className="align-top">
          <TableCell className="py-4 pr-6 whitespace-normal">
            <p className="text-navy-deep font-semibold">
              {row.name ?? row.email}
            </p>
            <p className="text-ink-muted text-body-sm mt-0.5">{row.email}</p>
          </TableCell>
          <TableCell className="py-4 pr-6">
            <Badge
              variant={row.method === "manual" ? "secondary" : "outline"}
              className="text-body-sm font-semibold"
            >
              {row.method === "manual" ? "Officer" : "Code"}
            </Badge>
          </TableCell>
          <TableCell className="text-gold-ink py-4 pr-6 text-right font-semibold tabular-nums">
            +{row.pointsEarned}
          </TableCell>
          <TableCell className="text-ink-muted text-body-sm py-4 pr-6 text-right tabular-nums">
            {formatEventTime(row.checkedInAt)}
          </TableCell>
          <TableCell className="py-4 text-right">
            <RemoveCheckIn
              name={row.name ?? row.email}
              points={row.pointsEarned}
              removing={removing}
              onRemove={() => onRemove(row.userId)}
            />
          </TableCell>
        </TableRow>
      ))}
    </>
  );
}

function RosterCards({
  rows,
  onRemove,
  removing,
}: {
  rows: RosterRow[];
  onRemove: (userId: string) => void;
  removing: boolean;
}) {
  return (
    <ul className="grid gap-3 md:hidden">
      {rows.map((row) => (
        <li
          key={row.userId}
          className="border-navy-deep rounded-[1.125rem] border-2 px-4 py-4"
        >
          <p className="text-navy-deep font-semibold">
            {row.name ?? row.email}
          </p>
          <p className="text-ink-muted text-body-sm mt-0.5 break-all">
            {row.email}
          </p>
          <div className="mt-3 flex flex-wrap items-center gap-2">
            <Badge
              variant={row.method === "manual" ? "secondary" : "outline"}
              className="text-body-sm font-semibold"
            >
              {row.method === "manual" ? "Officer" : "Code"}
            </Badge>
            <span className="text-gold-ink text-body-sm font-semibold tabular-nums">
              +{row.pointsEarned}
            </span>
          </div>
          <p className="text-ink-muted text-body-sm mt-2 tabular-nums">
            {formatEventTime(row.checkedInAt)}
          </p>
          <div className="mt-3">
            <RemoveCheckIn
              name={row.name ?? row.email}
              points={row.pointsEarned}
              removing={removing}
              onRemove={() => onRemove(row.userId)}
            />
          </div>
        </li>
      ))}
    </ul>
  );
}

function SkeletonRows() {
  return (
    <>
      {Array.from({ length: 5 }, (_, index) => (
        <TableRow key={index}>
          <TableCell className="py-4 pr-6">
            <Skeleton className="h-4 w-40" />
            <Skeleton className="mt-2 h-3 w-56" />
          </TableCell>
          <TableCell className="py-4 pr-6">
            <Skeleton className="h-5 w-16 rounded-full" />
          </TableCell>
          <TableCell className="py-4 pr-6">
            <Skeleton className="ml-auto h-4 w-8" />
          </TableCell>
          <TableCell className="py-4 pr-6">
            <Skeleton className="ml-auto h-4 w-28" />
          </TableCell>
          <TableCell className="py-4">
            <Skeleton className="ml-auto h-4 w-16" />
          </TableCell>
        </TableRow>
      ))}
    </>
  );
}

function RosterTable({ children }: { children: React.ReactNode }) {
  return (
    <Table label="Attendance" className="min-w-[34rem] text-left">
      <TableHeader>
        <TableRow>
          {/* w-full on the one elastic column; the rest hug their text. */}
          <TableHead className={cn(columnHeading, "w-full pr-6")}>
            Name
          </TableHead>
          <TableHead className={cn(columnHeading, "pr-6")}>Method</TableHead>
          <TableHead className={cn(columnHeading, "pr-6 text-right")}>
            Points
          </TableHead>
          <TableHead className={cn(columnHeading, "pr-6 text-right")}>
            Checked in
          </TableHead>
          <TableHead className={columnHeading}>
            <span className="sr-only">Actions</span>
          </TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>{children}</TableBody>
    </Table>
  );
}

function EventSkeleton() {
  return (
    <div aria-busy="true">
      <span className="sr-only">Loading event...</span>
      <Skeleton className="h-9 w-2/3" />
      <Skeleton className="mt-3 h-4 w-72" />
      <Skeleton className="mt-8 h-64 w-full rounded-[1.125rem]" />
      <div className="mt-14">
        <Skeleton className="h-6 w-48" />
      </div>
      <div className="mt-6 hidden md:block">
        <RosterTable>
          <SkeletonRows />
        </RosterTable>
      </div>
    </div>
  );
}

/** How often the door list is asked for again while the door can still fill. */
const DOOR_POLL_MS = 15_000;
/**
 * The longest wait before asking again for a door that is not open yet: long
 * enough not to chatter for hours, short enough to read a moved start time.
 */
const SCHEDULED_POLL_MAX_MS = 5 * 60_000;

export function EventAttendance({ eventId }: { eventId: string }) {
  const invalidate = useInvalidate();
  const transport = useTransport();
  const [email, setEmail] = useState("");

  const detail = useQuery(
    EventService.method.getById,
    { id: eventId },
    {
      // Members check in on their own phones, and the portal keeps an answer
      // fresh for two minutes, so without a poll the officer at the door would
      // watch a roster and a count that stop at what the page loaded with.
      // Only while the door can still fill: an archived, switched-off or past
      // event no longer changes under the officer. React Query leaves a hidden
      // tab alone, so a forgotten tab costs nothing.
      // A door that opens later is asked about when it opens, so the first
      // check-ins show within a poll of the doors opening, not every 15 s for
      // hours before.
      refetchInterval: ({ state: { data } }) => {
        if (!data || doorIsShut(data)) return false;
        if (!data.notYetOpen) return DOOR_POLL_MS;
        const untilOpen = dateOf(data.opensAt).getTime() - Date.now();
        return Math.min(
          Math.max(untilOpen || 0, DOOR_POLL_MS),
          SCHEDULED_POLL_MAX_MS,
        );
      },
      select: eventDetail,
    },
  );

  const refresh = async () => {
    await invalidate(
      EventService.method.getById,
      EventService.method.presentCode,
      EventService.method.listAll,
      ChapterService.method.overview,
      MemberService.method.list,
      MemberService.method.byId,
      MemberService.method.leaderboard,
    );
  };

  const manual = useMutation(EventService.method.manualCheckIn, {
    onSuccess: async (member) => {
      setEmail("");
      toast.success(`${member.name ?? member.email} added to the roster.`);
      await refresh();
    },
  });
  const remove = useMutation(EventService.method.removeCheckIn, {
    onSuccess: async () => {
      toast.success("Check-in removed.");
      await refresh();
    },
    onError: (error) => toast.error(errorText(error)),
  });
  // Never echo a code into the toast: toasts outlive the screen they were
  // raised on.
  const rotate = useMutation(EventService.method.regenerateCode, {
    onSuccess: async () => {
      toast.success("Every code shown so far has stopped working.");
      await refresh();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  if (detail.isPending) {
    return <EventSkeleton />;
  }
  // Only before the first answer: a poll that fails keeps the last roster on
  // screen, and the next one fills it in again.
  if (detail.error && !detail.data) {
    return (
      <QueryError query={detail} variant="card" className="border-navy-deep" />
    );
  }

  const {
    event,
    roster,
    rosterTotal,
    isPast,
    notYetOpen,
    opensAt,
    rsvps,
    waitlist,
    series,
  } = detail.data;

  // The same facts the check-in procedure tests before it lets anyone in, so
  // the panel cannot advertise a door the server would refuse.
  const state: DoorState = event.archivedAt
    ? "archived"
    : !event.checkInEnabled || isPast
      ? "closed"
      : notYetOpen
        ? "scheduled"
        : "open";

  const overCapacity =
    event.maxCheckIns != null && event.currentCheckIns > event.maxCheckIns;

  const exportAttendance = async () => {
    try {
      const answer = await callUnaryMethod(
        transport,
        EventService.method.exportAttendance,
        { id: eventId },
      );
      const rows = exportRows(answer.rows);
      const { truncated } = answer;
      const csv = toCsv([
        ["Name", "Email", "Method", "Points", "Checked in"],
        ...rows.map((row) => [
          row.name ?? "",
          row.email,
          row.method,
          row.pointsEarned,
          row.checkedInAt.toISOString(),
        ]),
      ]);
      downloadCsv(
        `${event.title.replace(/[^\w-]+/g, "-")}-attendance.csv`,
        csv,
      );
      toast.success(
        truncated
          ? `Exported the first ${rows.length} check-ins.`
          : `Exported ${rows.length} check-in${rows.length === 1 ? "" : "s"}.`,
      );
    } catch (error) {
      toast.error(errorText(error));
    }
  };

  return (
    <div>
      {/* No <Toaster /> here — the officer layout already mounts one for this
          whole subtree, and two mounted Toasters render every toast twice. */}

      {/* Deliberately an h2-sized h1: on this screen the title is the label and
          the code is the content. */}
      <div className="flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between">
        <div>
          <div className="flex flex-wrap items-center gap-3">
            <h1 className="font-poster text-navy-deep text-[clamp(1.75rem,5vw,2.75rem)] leading-[0.95] text-balance break-words">
              {event.title}
            </h1>
            <CheckInStatus state={state} opensAt={opensAt} />
            {series && (
              <span className="text-ink-muted text-body-sm">
                Repeats{" "}
                {series.cadence === "biweekly"
                  ? "every two weeks"
                  : "every week"}
              </span>
            )}
          </div>
          <p className="text-ink-muted text-body mt-2">
            {formatEventTime(event.startsAt)}
            {event.location ? ` · ${event.location}` : ""}
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {(state === "open" || state === "scheduled") && (
            <Button asChild className="min-h-11 w-full px-4 sm:w-auto">
              <Link href={`/portal/admin/events/${event.id}/present`}>
                Open projector view
              </Link>
            </Button>
          )}
        </div>
      </div>

      {/* Overview Grid: QR Preview & Quick Metrics */}
      <div className="mt-8 grid gap-6 md:grid-cols-[auto_1fr]">
        {/* Preview of the wall QR */}
        <div className="bg-navy-deep border-navy-deep relative flex flex-col justify-between overflow-hidden rounded-[1.125rem] border-2 p-6 text-white md:w-80">
          <div className="relative">
            <p className="text-body-sm text-gold-bright font-bold">
              Check-in QR
            </p>
            {state === "open" || state === "scheduled" ? (
              <div className="mt-4 flex justify-center">
                <RotatingCheckInQr
                  eventId={event.id}
                  className="size-48 rounded-lg bg-white p-3 sm:size-52"
                />
              </div>
            ) : (
              <p className="text-body-sm mt-4 text-white/75">
                {state === "archived"
                  ? "This event is archived. The QR will not admit anyone, and these check-ins count toward nobody's points or voting until you restore it."
                  : isPast
                    ? "Check-in closed automatically 24 hours after this event started."
                    : "Check-in is closed. Members who scan this QR will be turned away."}
              </p>
            )}
          </div>
          <p className="relative mt-4 text-sm text-white/75">
            The QR stays the same for the whole event. Revoke it if a photo of
            it gets shared.
          </p>
          <div className="relative mt-4">
            <ConfirmDialog
              title="Revoke the codes on screen?"
              body="Every QR shown so far, including the one on screen this second, stops working at once. The screen picks up a fresh one within a few seconds."
              action="Yes, revoke"
              danger
              onConfirm={() => rotate.mutate({ id: event.id })}
            >
              <Button
                variant="outline"
                disabled={rotate.isPending}
                className="text-navy-deep min-h-11 px-4"
              >
                {rotate.isPending ? "Revoking..." : "Revoke codes"}
              </Button>
            </ConfirmDialog>
          </div>
        </div>

        {/* Quick event stats */}
        <div className="grid grid-cols-2 gap-3 sm:gap-4">
          <div className="border-navy-deep flex flex-col rounded-[1.125rem] border-2 bg-white p-5">
            <span className="text-body-sm text-navy-deep text-xs font-bold">
              Attendance
            </span>
            <div className="mt-4">
              <span className="font-poster text-navy-deep block text-3xl tabular-nums sm:text-4xl">
                {rosterTotal}
              </span>
              <span className="text-ink-muted text-body-sm mt-1 block tabular-nums">
                {event.maxCheckIns !== null
                  ? `of ${event.maxCheckIns} seats filled`
                  : "unlimited capacity"}
              </span>
            </div>
            {overCapacity && (
              <p className="text-destructive mt-2 text-xs font-medium">
                Over capacity limit.
              </p>
            )}
          </div>

          <div className="border-navy-deep flex flex-col rounded-[1.125rem] border-2 bg-white p-5">
            <span className="text-body-sm text-navy-deep text-xs font-bold">
              Points
            </span>
            <div className="mt-4">
              <span className="font-poster text-navy-deep block text-3xl tabular-nums sm:text-4xl">
                +{event.pointsValue}
              </span>
              <span className="text-ink-muted text-body-sm mt-1 block">
                per person who checks in.
              </span>
            </div>
          </div>

          <div className="border-navy-deep col-span-2 rounded-[1.125rem] border-2 bg-white p-5">
            <span className="text-body-sm text-navy-deep text-xs font-bold">
              RSVPs
            </span>
            <span className="font-poster text-navy-deep mt-4 block text-3xl tabular-nums sm:text-4xl">
              {rsvps.length}
            </span>
            {rsvps.length > 0 ? (
              <ul className="text-ink-muted text-body-sm mt-3 flex flex-wrap gap-x-4 gap-y-1">
                {rsvps.map((row) => (
                  <li key={row.userId} className="break-all">
                    {row.name ?? row.email}
                  </li>
                ))}
              </ul>
            ) : (
              <p className="text-ink-muted text-body-sm mt-1">
                Nobody has RSVPed yet.
              </p>
            )}
            {waitlist.length > 0 && (
              <div className="border-navy-deep mt-5 border-t-2 pt-4">
                <span className="text-body-sm text-navy-deep text-xs font-bold">
                  Waitlist
                </span>
                <ol className="text-ink-muted text-body-sm mt-2 grid list-inside list-decimal gap-1">
                  {waitlist.map((row) => (
                    <li key={row.userId} className="break-all">
                      {row.name ?? row.email}
                    </li>
                  ))}
                </ol>
              </div>
            )}
          </div>
        </div>
      </div>

      <div className="mt-12">
        <div className="mb-4 flex flex-wrap items-baseline justify-between gap-4">
          <div>
            <p className={kicker}>Roster</p>
            <h2 className="text-navy-deep text-h3 mt-2 font-extrabold tabular-nums">
              {rosterTotal} checked in
              {event.maxCheckIns !== null ? ` of ${event.maxCheckIns}` : ""}
            </h2>
            {/* The last roster stays up when a poll fails, so say how old it is:
                an expired session or a lost connection would otherwise freeze
                the list with no sign. Gone with the next good answer. */}
            {detail.isRefetchError && (
              <p
                role="status"
                className="text-destructive text-body-sm mt-1 font-medium"
              >
                Couldn&apos;t refresh. Showing the roster as of{" "}
                {formatClock(new Date(detail.dataUpdatedAt))}.
              </p>
            )}
          </div>
          {rosterTotal > 0 && (
            <Button
              variant="outline"
              onClick={() => void exportAttendance()}
              className="min-h-11 px-4"
            >
              Export CSV
            </Button>
          )}
        </div>

        <div>
          {roster.length > 0 ? (
            <>
              <RosterCards
                rows={roster}
                removing={remove.isPending}
                onRemove={(userId) =>
                  remove.mutate({ eventId: event.id, userId })
                }
              />
              <div className="hidden md:block">
                <div className="border-navy-deep overflow-hidden rounded-[1.125rem] border-2 bg-white">
                  <RosterTable>
                    <RosterRows
                      rows={roster}
                      removing={remove.isPending}
                      onRemove={(userId) =>
                        remove.mutate({ eventId: event.id, userId })
                      }
                    />
                  </RosterTable>
                </div>
              </div>
            </>
          ) : (
            <EmptyState
              title="Nobody has checked in yet."
              body="Open the projector for members to scan, or add someone below."
            />
          )}
        </div>
      </div>

      <Card className="mt-10 shadow-none">
        <CardHeader className="border-navy-deep border-b-2">
          <CardTitle className="text-navy-deep text-h3 font-extrabold">
            Manual check-in
          </CardTitle>
        </CardHeader>
        <CardContent>
          <form
            className="flex flex-wrap items-end gap-3"
            onSubmit={(submitEvent) => {
              submitEvent.preventDefault();
              if (!email.trim()) return;
              manual.mutate({ eventId: event.id, email });
            }}
          >
            <div className="w-full min-w-0 flex-1 sm:min-w-64">
              <Label
                htmlFor="manual-email"
                className="text-body-sm text-navy-deep font-bold"
              >
                Member email
              </Label>
              <Input
                id="manual-email"
                type="email"
                required
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
                enterKeyHint="go"
                value={email}
                onChange={(changeEvent) => setEmail(changeEvent.target.value)}
                placeholder="member@gatech.edu"
                className="mt-2 h-11 focus-visible:bg-white"
              />
            </div>
            <Button
              type="submit"
              disabled={manual.isPending}
              className="h-11 w-full sm:w-auto"
            >
              {manual.isPending ? "Adding..." : "Add to roster"}
            </Button>
          </form>

          <p className="text-ink-muted text-body-sm max-w-measure mt-4">
            They have to have signed in to the portal at least once, and they
            earn the same{" "}
            <span className="tabular-nums">{event.pointsValue}</span> points as
            everyone who used the code.
          </p>

          {manual.error && (
            <Alert variant="destructive" className="border-navy-deep mt-4">
              <AlertDescription>{errorText(manual.error)}</AlertDescription>
            </Alert>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
