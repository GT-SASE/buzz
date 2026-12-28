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

import { revalidatePublicCalendar } from "~/app/portal/(member)/admin/revalidate-calendar";
import { QueryError } from "~/app/portal/_components/query-error";
import { RotatingCheckInQr } from "~/app/portal/_components/rotating-check-in-qr";
import { EmptyState } from "~/app/portal/_components/portal-ui";
import { downloadCsv, toCsv } from "~/app/portal/_lib/csv";
import { formatCsvTime, formatEventTime } from "~/app/portal/_lib/format";
import { formatClock } from "~/lib/event-time";
import { PageTitle } from "~/app/portal/_components/page-title";
import {
  display,
  openSquare,
  panel,
  ruledList,
  sectionTitle,
} from "~/app/portal/_components/styles";
import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import { Alert, AlertDescription } from "~/components/ui/alert";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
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
import { dropCache } from "~/rpc/drop-cache";
import {
  dateOf,
  doorIsShut,
  eventDetail,
  eventFeedback,
  exportRows,
  rosterInput,
  type RosterRow,
} from "~/rpc/events";
import { errorText, isRefused } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";

type DoorState = "open" | "scheduled" | "closed" | "archived";

const columnHeading = "h-auto py-3";

/**
 * The door, as a state rather than a sentence. The open one has a square, so it
 * differs without relying on colour.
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
    <p className="text-navy-deep flex items-center gap-2 text-sm font-extrabold">
      {open && <span aria-hidden="true" className={openSquare} />}
      {open
        ? "Check-in open"
        : state === "scheduled"
          ? `Opens ${formatEventTime(opensAt)}`
          : state === "archived"
            ? "Archived"
            : "Check-in closed"}
    </p>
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
              {row.method === "manual" ? "Manual" : "Code"}
            </Badge>
          </TableCell>
          <TableCell className="text-navy-deep py-4 pr-6 text-right font-extrabold tabular-nums">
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

function RosterList({
  rows,
  onRemove,
  removing,
}: {
  rows: RosterRow[];
  onRemove: (userId: string) => void;
  removing: boolean;
}) {
  return (
    <ul className={cn(ruledList, "md:hidden")}>
      {rows.map((row) => (
        <li key={row.userId} className="flex items-center gap-3 py-3">
          <div className="min-w-0 flex-1">
            <p className="text-navy-deep font-extrabold break-words">
              {row.name ?? row.email}
            </p>
            <p className="text-ink-muted text-sm break-all">{row.email}</p>
            <p className="text-ink-muted mt-1 flex flex-wrap items-center gap-x-2 text-[0.8125rem] tabular-nums">
              <Badge
                variant={row.method === "manual" ? "secondary" : "outline"}
                className="font-semibold"
              >
                {row.method === "manual" ? "Manual" : "Code"}
              </Badge>
              <span className="text-navy-deep font-extrabold">
                +{row.pointsEarned}
              </span>
              <span>{formatEventTime(row.checkedInAt)}</span>
            </p>
          </div>
          <RemoveCheckIn
            name={row.name ?? row.email}
            points={row.pointsEarned}
            removing={removing}
            onRemove={() => onRemove(row.userId)}
          />
        </li>
      ))}
    </ul>
  );
}

/** What members said of the event, added up, with no names. */
function Feedback({ eventId }: { eventId: string }) {
  const feedback = useQuery(
    EventService.method.feedback,
    { eventId },
    { select: eventFeedback },
  );
  if (feedback.error && (!feedback.data || isRefused(feedback.error))) {
    return <QueryError query={feedback} className="mt-8" />;
  }
  if (!feedback.data || feedback.data.count === 0) return null;
  const { count, average, ratings, comments } = feedback.data;

  return (
    <section aria-labelledby="feedback-heading" className="mt-8">
      <h2 id="feedback-heading" className={sectionTitle}>
        Feedback
      </h2>
      {average === null ? (
        <p className="text-ink-muted mt-2 text-sm">
          {count} {count === 1 ? "answer" : "answers"}. Shown after 3 answers
        </p>
      ) : (
        <>
          <p className="text-ink-muted mt-2 flex items-baseline gap-2 text-[0.9375rem]">
            <span className={cn(display, "text-3xl")}>
              {average.toFixed(1)}
            </span>{" "}
            <span>average of {count}</span>
          </p>
          <ul
            aria-label="Answers by rating"
            className="text-ink-muted mt-2 flex flex-wrap gap-x-4 gap-y-1 text-sm tabular-nums"
          >
            {ratings.map((answers, index) => (
              <li key={index}>
                <span className="text-navy-deep font-extrabold">
                  {index + 1}
                </span>
                : {answers}
              </li>
            ))}
          </ul>
          {comments.length > 0 && (
            <ul aria-label="Comments" className={cn(ruledList, "mt-3")}>
              {comments.map((comment, index) => (
                <li
                  key={index}
                  className="text-navy-deep py-3 break-words whitespace-pre-wrap"
                >
                  {comment}
                </li>
              ))}
            </ul>
          )}
        </>
      )}
    </section>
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
      <Skeleton className="h-7 w-2/3 rounded lg:h-12" />
      <Skeleton className="mt-3 h-4 w-72 max-w-full rounded" />
      <Skeleton className="mt-5 h-28 w-full rounded" />
      <Skeleton className="mt-8 h-6 w-48 rounded" />
      <ul className={cn(ruledList, "mt-3 md:hidden")}>
        {[0, 1, 2].map((row) => (
          <li key={row} className="py-3">
            <Skeleton className="h-4 w-40 rounded" />
            <Skeleton className="mt-2 h-3 w-56 max-w-full rounded" />
          </li>
        ))}
      </ul>
      <div className="mt-3 hidden md:block">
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
  const [exporting, setExporting] = useState(false);

  const detail = useQuery(EventService.method.getById, rosterInput(eventId), {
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
  });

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

  // The first and last check-in of a 0-point event with check-in closed decide
  // whether the public pages call it a campus listing.
  const refreshRoster = async () => {
    const shown = detail.data?.event;
    if (shown?.pointsValue === 0 && !shown.checkInEnabled) {
      await dropCache(
        revalidatePublicCalendar,
        "The public calendar may take a moment to update.",
      );
    }
    await refresh();
  };

  const manual = useMutation(EventService.method.manualCheckIn, {
    onSuccess: async (member) => {
      setEmail("");
      toast.success(`${member.name ?? member.email} added to the roster.`);
      await refreshRoster();
    },
  });
  const remove = useMutation(EventService.method.removeCheckIn, {
    onSuccess: async () => {
      toast.success("Check-in removed.");
      await refreshRoster();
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
  // A poll that fails keeps the last roster on screen, and the next one fills it
  // in again. One that is refused does not.
  if (detail.error && (!detail.data || isRefused(detail.error))) {
    return <QueryError query={detail} variant="card" />;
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
    setExporting(true);
    try {
      const answer = await callUnaryMethod(
        transport,
        EventService.method.exportAttendance,
        { id: eventId },
      );
      const rows = exportRows(answer.rows);
      const { truncated } = answer;
      const csv = toCsv([
        ["Name", "Email", "Method", "Points", "Checked in (Atlanta time)"],
        ...rows.map((row) => [
          row.name ?? "",
          row.email,
          row.method,
          row.pointsEarned,
          formatCsvTime(row.checkedInAt),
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
    } finally {
      setExporting(false);
    }
  };

  return (
    <div>
      {/* No <Toaster /> here — the officer layout already mounts one for this
          whole subtree, and two mounted Toasters render every toast twice. */}
      <PageTitle title={event.title} />
      <p className="text-ink-muted mt-2 text-[0.9375rem]">
        {[
          formatEventTime(event.startsAt),
          event.location,
          `+${event.pointsValue} per check-in`,
        ]
          .filter(Boolean)
          .join(", ")}
      </p>
      {series && (
        <p className="text-ink-muted text-sm">
          Repeats{" "}
          {series.cadence === "biweekly" ? "every two weeks" : "every week"}
        </p>
      )}

      <div
        className={cn(
          "mt-5 grid gap-4 sm:grid-cols-[minmax(0,1fr)_auto] sm:items-center",
          state === "open"
            ? "border-navy-deep border-2 p-4 sm:p-6"
            : "border-sand border-y py-4",
        )}
      >
        <div className="min-w-0">
          <CheckInStatus state={state} opensAt={opensAt} />
          <h2 className="text-ink-muted mt-2 flex flex-wrap items-baseline gap-x-2 text-[0.9375rem]">
            <span className={cn(display, "text-5xl leading-none")}>
              {rosterTotal}
            </span>{" "}
            <span>checked in</span>{" "}
            {event.maxCheckIns !== null && (
              <span className="tabular-nums">of {event.maxCheckIns} seats</span>
            )}
          </h2>
          {overCapacity && (
            <p className="text-destructive mt-1 text-sm font-bold">
              Over capacity limit
            </p>
          )}
          {/* The last roster stays up when a poll fails, so say how old it is:
              an expired session or a lost connection would otherwise freeze the
              list with no sign. Gone with the next good answer. */}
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
        {(state === "open" || state === "scheduled") && (
          <Button asChild className="min-h-11 w-full px-4 sm:w-auto">
            <Link href={`/portal/admin/events/${event.id}/present`}>
              Open projector view
            </Link>
          </Button>
        )}
      </div>

      <div className="mt-8 grid gap-8 lg:grid-cols-[minmax(0,1fr)_18rem] lg:grid-rows-[auto_1fr] lg:items-start">
        <aside
          aria-label="Check-in QR"
          className={cn(panel, "p-4 lg:col-start-2 lg:rounded-b-none lg:pb-2")}
        >
          <div>
            <h2 className={sectionTitle}>Check-in QR</h2>
            {state === "open" || state === "scheduled" ? (
              <div className="mt-3 flex justify-center">
                <RotatingCheckInQr
                  eventId={event.id}
                  className="size-48 rounded bg-white p-3 sm:size-52"
                />
              </div>
            ) : (
              <p className="text-ink-muted mt-2 text-sm">
                {state === "archived"
                  ? "Archived. The QR admits no one, and these check-ins do not count toward points or voting until you restore it."
                  : isPast
                    ? "Check-in closed 24 hours after the start."
                    : "Check-in is closed. The QR admits no one."}
              </p>
            )}
            <div className="mt-3">
              <ConfirmDialog
                title="Revoke the codes on screen?"
                body="Every QR shown so far, and any photo of it, stops working at once. The screen gets a new one within a few seconds."
                action="Yes, revoke"
                danger
                onConfirm={() => rotate.mutate({ id: event.id })}
              >
                <Button
                  variant="outline"
                  disabled={rotate.isPending}
                  className="border-navy text-navy min-h-11 w-full px-4"
                >
                  {rotate.isPending ? "Revoking..." : "Revoke codes"}
                </Button>
              </ConfirmDialog>
            </div>
          </div>
        </aside>

        <div className="min-w-0 lg:col-start-1 lg:row-span-2 lg:row-start-1">
          <h2 className={sectionTitle}>Manual check-in</h2>
          <form
            className="mt-3 flex flex-wrap items-end gap-3"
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
                aria-describedby="manual-email-hint"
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
          <p id="manual-email-hint" className="text-ink-muted mt-2 text-sm">
            They must have signed in to the portal once.
          </p>
          {manual.error && (
            <Alert variant="destructive" className="mt-4">
              <AlertDescription>{errorText(manual.error)}</AlertDescription>
            </Alert>
          )}

          <div className="mt-8 mb-2 flex flex-wrap items-center justify-between gap-3">
            <h2 className={sectionTitle}>Roster</h2>
            {rosterTotal > 0 && (
              <Button
                variant="outline"
                disabled={exporting}
                onClick={() => void exportAttendance()}
                className="border-navy text-navy min-h-11 px-4"
              >
                {exporting ? "Exporting..." : "Export CSV"}
              </Button>
            )}
          </div>
          {roster.length > 0 ? (
            <>
              {roster.length < rosterTotal && (
                <p className="text-ink-muted mb-2 text-sm">
                  Showing the newest {roster.length} of {rosterTotal}.
                </p>
              )}
              <RosterList
                rows={roster}
                removing={remove.isPending}
                onRemove={(userId) =>
                  remove.mutate({ eventId: event.id, userId })
                }
              />
              <div className="hidden md:block">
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
            </>
          ) : (
            <EmptyState title="No check-ins yet" />
          )}
          <Feedback eventId={event.id} />
        </div>

        {/* After the main column, so a phone reaches manual check-in first. On a
            laptop it closes the gap and reads as one panel with the QR. */}
        <aside
          aria-label="RSVPs"
          className={cn(
            panel,
            "grid gap-6 p-4 lg:col-start-2 lg:row-start-2 lg:-mt-8 lg:rounded-t-none",
          )}
        >
          <div>
            <h2 className={sectionTitle}>RSVPs</h2>
            <p className={cn(display, "mt-1 text-2xl")}>{rsvps.length}</p>
            {rsvps.length > 0 && (
              <ul className="text-ink-muted mt-2 flex flex-wrap gap-x-4 gap-y-1 text-sm lg:grid">
                {rsvps.map((row) => (
                  <li key={row.userId} className="break-all">
                    {row.name ?? row.email}
                  </li>
                ))}
              </ul>
            )}
          </div>

          {waitlist.length > 0 && (
            <div>
              <h2 className={sectionTitle}>Waitlist</h2>
              <ol className="text-ink-muted mt-2 grid list-inside list-decimal gap-1 text-sm">
                {waitlist.map((row) => (
                  <li key={row.userId} className="break-all">
                    {row.name ?? row.email}
                  </li>
                ))}
              </ol>
            </div>
          )}
        </aside>
      </div>
    </div>
  );
}
