"use client";

import { ChapterService } from "@buzz/contract/gen/buzz/v1/chapter_pb";
import { ElectionService } from "@buzz/contract/gen/buzz/v1/election_pb";
import { EventService } from "@buzz/contract/gen/buzz/v1/event_pb";
import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import Link from "next/link";
import { useId, useState } from "react";
import { toast } from "sonner";

import { QueryError } from "~/app/portal/_components/query-error";
import {
  formatEventTime,
  fromLocalInputValue,
  toLocalInputValue,
} from "~/app/portal/_lib/format";
import { noticeToast } from "~/app/portal/_lib/notice";
import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "~/components/ui/dialog";
import { Input } from "~/components/ui/input";
import { Label } from "~/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select";
import { Skeleton } from "~/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";
import { Textarea } from "~/components/ui/textarea";
import { cn } from "~/lib/utils";
import {
  cadenceEnum,
  eventFields,
  listedEvents,
  scopeEnum,
  timestampOrUnset,
  type Cadence,
  type ListedEvent,
  type Scope,
} from "~/rpc/events";
import { toNotice } from "~/rpc/common";
import { dropCache } from "~/rpc/drop-cache";
import { errorText } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";
import { revalidatePublicCalendar } from "./revalidate-calendar";
import {
  adminEventFilters,
  visibleEvents,
  type AdminEventFilter,
} from "./visible-events";

const CALENDAR_STALE = "The public calendar may take a moment to update.";

type AdminEvent = ListedEvent;

/**
 * Asks whether a change to one occurrence of a repeating event is for that
 * occurrence only or for it and every later one. Earlier occurrences are never
 * touched.
 */
function ScopeDialog({
  open,
  onOpenChange,
  title,
  description,
  busy,
  onChoose,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description: string;
  busy: boolean;
  onChoose: (scope: Scope) => void;
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle className="font-display text-navy text-h3 font-bold">
            {title}
          </DialogTitle>
          <DialogDescription>{description}</DialogDescription>
        </DialogHeader>
        <div className="grid gap-3">
          <Button
            type="button"
            variant="outline"
            disabled={busy}
            onClick={() => onChoose("one")}
            className="border-hairline text-navy hover:bg-cream min-h-11 justify-start font-semibold"
          >
            Only this event
          </Button>
          <Button
            type="button"
            disabled={busy}
            onClick={() => onChoose("future")}
            className="bg-navy hover:bg-navy-deep min-h-11 justify-start font-semibold text-white"
          >
            This and all later events
          </Button>
        </div>
        <DialogFooter>
          <DialogClose asChild>
            <Button type="button" variant="ghost" className="min-h-11">
              Cancel
            </Button>
          </DialogClose>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

const cadenceLabel = (cadence: Cadence) =>
  cadence === "biweekly" ? "every two weeks" : "every week";

/** FormData entries are `string | File`; only the string case is ever real here. */
const text = (value: FormDataEntryValue | null) =>
  typeof value === "string" ? value.trim() : "";

type FormValues = {
  title: string;
  startsAt: Date;
  pointsValue: number;
  location: string | undefined;
  description: string | undefined;
  maxCheckIns: number | null;
  repeatCount: number | undefined;
  repeatUntil: string;
};

function readValues(form: HTMLFormElement): FormValues {
  const data = new FormData(form);
  const capacity = text(data.get("maxCheckIns"));
  const description = text(data.get("description"));
  const location = text(data.get("location"));

  return {
    title: text(data.get("title")),
    startsAt: fromLocalInputValue(text(data.get("startsAt"))),
    pointsValue: Number(text(data.get("pointsValue"))),
    location: location || undefined,
    description: description || undefined,
    maxCheckIns: capacity ? Number(capacity) : null,
    repeatCount: Number(text(data.get("repeatCount"))) || undefined,
    repeatUntil: text(data.get("repeatUntil")),
  };
}

function EventForm({
  event,
  onDone,
}: {
  event?: AdminEvent;
  onDone: () => void;
}) {
  const invalidate = useInvalidate();
  const [limited, setLimited] = useState(event?.maxCheckIns != null);
  const [cadence, setCadence] = useState<Cadence | "none">("none");
  const [endMode, setEndMode] = useState<"count" | "until">("count");
  // The form values waiting on a "this event or all later ones" answer.
  const [pending, setPending] = useState<FormValues | null>(null);

  // Not just the list. The attendance and projector screens read `getById`,
  // and the overview strip on this same page counts events.
  const refresh = async () => {
    await Promise.all([
      invalidate(
        EventService.method.listAll,
        EventService.method.getById,
        ChapterService.method.overview,
        ChapterService.method.attendance,
        ChapterService.method.turnout,
      ),
      dropCache(revalidatePublicCalendar, CALENDAR_STALE),
    ]);
    onDone();
  };

  const create = useMutation(EventService.method.create, {
    onSuccess: async (created) => {
      toast.success(
        created.occurrences > 1
          ? `${created.occurrences} events created.`
          : "Event created.",
      );
      await refresh();
    },
    onError: (e) => toast.error(errorText(e)),
  });
  const update = useMutation(EventService.method.update, {
    onSuccess: async ({ invites, occurrences, promoted }) => {
      const { kind, message } = noticeToast(toNotice(invites), {
        done:
          (occurrences > 1
            ? `Changes saved on ${occurrences} events.`
            : "Changes saved.") +
          (promoted > 0
            ? ` ${promoted} ${promoted === 1 ? "person" : "people"} moved off the waitlist.`
            : ""),
        unit: "calendar update",
        audience: "RSVPs",
        followUp: "Tell those members the new time or place.",
      });
      toast[kind](message);
      await refresh();
    },
    onError: (e) => toast.error(errorText(e)),
  });

  const busy = create.isPending || update.isPending;

  return (
    <form
      className="grid gap-5"
      onSubmit={(submitEvent) => {
        submitEvent.preventDefault();
        const read = readValues(submitEvent.currentTarget);
        if (event?.series) {
          setPending(read);
          return;
        }
        const { repeatCount, repeatUntil, ...values } = read;
        if (event) {
          update.mutate({
            ...eventFields(values),
            id: event.id,
            scope: scopeEnum("one"),
          });
        } else if (cadence === "none") {
          create.mutate(eventFields(values));
        } else {
          create.mutate({
            ...eventFields(values),
            repeat: {
              cadence: cadenceEnum(cadence),
              ...(endMode === "count"
                ? { count: repeatCount }
                : {
                    until: timestampOrUnset(
                      fromLocalInputValue(`${repeatUntil}T23:59`),
                    ),
                  }),
            },
          });
        }
      }}
    >
      <ScopeDialog
        open={pending !== null}
        onOpenChange={(open) => {
          if (!open) setPending(null);
        }}
        title="Edit a repeating event"
        description={`"${event?.title ?? ""}" repeats ${cadenceLabel(event?.series?.cadence ?? "weekly")}. Apply these changes to this event only, or to it and every later one? Later events only take the fields you changed.`}
        busy={update.isPending}
        onChoose={(scope) => {
          if (!pending || !event) return;
          update.mutate({
            ...eventFields(pending),
            id: event.id,
            scope: scopeEnum(scope),
          });
          setPending(null);
        }}
      />
      <div className="grid gap-2">
        <Label htmlFor="title">Event title</Label>
        <Input
          id="title"
          name="title"
          required
          maxLength={200}
          defaultValue={event?.title ?? ""}
          className="font-display text-base font-bold"
        />
      </div>

      <div className="grid gap-5 sm:grid-cols-2">
        <div className="grid gap-2">
          <Label htmlFor="startsAt">Starts (Atlanta time)</Label>
          <Input
            id="startsAt"
            name="startsAt"
            type="datetime-local"
            required
            defaultValue={event ? toLocalInputValue(event.startsAt) : undefined}
            className="text-base tabular-nums"
          />
        </div>

        <div className="grid gap-2">
          <Label htmlFor="pointsValue">Points for attending</Label>
          <Input
            id="pointsValue"
            name="pointsValue"
            type="number"
            min={0}
            max={100}
            required
            defaultValue={event?.pointsValue ?? 10}
            className="text-base tabular-nums"
          />
        </div>

        <div className="grid gap-2">
          <Label htmlFor="capacityMode">Capacity</Label>
          <Select
            value={limited ? "limited" : "unlimited"}
            onValueChange={(value) => setLimited(value === "limited")}
          >
            <SelectTrigger
              id="capacityMode"
              className="h-auto min-h-11 w-full text-base"
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="unlimited">No limit</SelectItem>
              <SelectItem value="limited">Limited</SelectItem>
            </SelectContent>
          </Select>
        </div>

        {limited && (
          <div className="grid gap-2">
            <Label htmlFor="maxCheckIns">Seats</Label>
            <Input
              id="maxCheckIns"
              name="maxCheckIns"
              type="number"
              min={1}
              required
              defaultValue={event?.maxCheckIns ?? ""}
              aria-describedby="seats-help"
              className="text-base tabular-nums"
            />
            <p id="seats-help" className="text-ink-muted text-body-sm">
              RSVPs past this go on a waitlist. Raising it moves people off the
              waitlist, first in line first.
            </p>
          </div>
        )}
      </div>

      {!event && (
        <div className="border-hairline grid gap-5 rounded-lg border p-4 sm:grid-cols-2">
          <div className="grid gap-2">
            <Label htmlFor="repeatMode">Repeats</Label>
            <Select
              value={cadence}
              onValueChange={(value) => setCadence(value as Cadence | "none")}
            >
              <SelectTrigger
                id="repeatMode"
                className="h-auto min-h-11 w-full text-base"
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="none">Does not repeat</SelectItem>
                <SelectItem value="weekly">Every week</SelectItem>
                <SelectItem value="biweekly">Every two weeks</SelectItem>
              </SelectContent>
            </Select>
          </div>

          {cadence !== "none" && (
            <>
              <div className="grid gap-2">
                <Label htmlFor="repeatEnd">Ends</Label>
                <Select
                  value={endMode}
                  onValueChange={(value) =>
                    setEndMode(value as "count" | "until")
                  }
                >
                  <SelectTrigger
                    id="repeatEnd"
                    className="h-auto min-h-11 w-full text-base"
                  >
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="count">
                      After a number of events
                    </SelectItem>
                    <SelectItem value="until">On a date</SelectItem>
                  </SelectContent>
                </Select>
              </div>
              {endMode === "count" ? (
                <div className="grid gap-2">
                  <Label htmlFor="repeatCount">Number of events</Label>
                  <Input
                    id="repeatCount"
                    name="repeatCount"
                    type="number"
                    min={2}
                    max={26}
                    required
                    defaultValue={8}
                    className="text-base tabular-nums"
                  />
                </div>
              ) : (
                <div className="grid gap-2">
                  <Label htmlFor="repeatUntil">Last day</Label>
                  <Input
                    id="repeatUntil"
                    name="repeatUntil"
                    type="date"
                    required
                    className="text-base tabular-nums"
                  />
                </div>
              )}
              <p className="text-ink-muted text-body-sm sm:col-span-2">
                Each one is its own event with its own check-in and RSVPs, at
                the same time of day. At most 26.
              </p>
            </>
          )}
        </div>
      )}

      <div className="grid gap-2">
        <Label htmlFor="location">Location</Label>
        <Input
          id="location"
          name="location"
          maxLength={200}
          defaultValue={event?.location ?? ""}
          className="text-base"
        />
      </div>

      <div className="grid gap-2">
        <Label htmlFor="description">Description</Label>
        <Textarea
          id="description"
          name="description"
          rows={3}
          maxLength={1000}
          defaultValue={event?.description ?? ""}
          className="text-base"
        />
      </div>

      {/* Editing the value re-prices future attendance only. */}
      {event && (
        <p className="border-hairline text-ink-muted text-body-sm border-t pt-4">
          Changing the points here affects check-ins from now on. Members who
          already attended keep what they earned.
        </p>
      )}

      <DialogFooter className="mt-2 gap-2 sm:gap-2">
        <DialogClose asChild>
          <Button type="button" variant="outline" className="min-h-11">
            Cancel
          </Button>
        </DialogClose>
        <Button type="submit" disabled={busy} className="min-h-11">
          {busy ? "Saving..." : event ? "Save changes" : "Create event"}
        </Button>
      </DialogFooter>
    </form>
  );
}

/** Create and edit share one dialog; the trigger decides which it is. */
function EventDialog({
  event,
  trigger,
}: {
  event?: AdminEvent;
  trigger: React.ReactNode;
}) {
  const [open, setOpen] = useState(false);

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>{trigger}</DialogTrigger>
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle className="font-display text-navy text-h3 font-bold">
            {event ? "Edit event" : "New event"}
          </DialogTitle>
          <DialogDescription>
            {event
              ? "Attendance already recorded keeps the points it was stamped with."
              : "Check-in opens two hours before it starts, with a check-in QR."}
          </DialogDescription>
        </DialogHeader>
        <EventForm event={event} onDone={() => setOpen(false)} />
      </DialogContent>
    </Dialog>
  );
}

function StatusBadges({ event }: { event: AdminEvent }) {
  const archived = event.archivedAt !== null;
  const full =
    event.maxCheckIns !== null && event.attendees >= event.maxCheckIns;

  return (
    <div className="flex flex-wrap items-center gap-1.5">
      {archived ? (
        <Badge
          variant="secondary"
          className="border-hairline bg-cream/70 text-ink-muted"
        >
          Archived
        </Badge>
      ) : event.checkInEnabled && event.notYetOpen ? (
        <Badge variant="outline" className="border-hairline text-ink-muted">
          Opens {formatEventTime(event.opensAt)}
        </Badge>
      ) : event.checkInEnabled ? (
        <Badge className="gap-1.5 border-emerald-600/30 bg-emerald-600/10 font-medium text-emerald-800 shadow-none">
          <span className="size-1.5 animate-pulse rounded-full bg-emerald-600" />
          Check-in open
        </Badge>
      ) : (
        <Badge variant="outline" className="border-hairline text-ink-muted">
          Check-in closed
        </Badge>
      )}
      {full && <Badge variant="destructive">At capacity</Badge>}
      {event.series && (
        <Badge variant="outline" className="border-hairline text-ink-muted">
          Repeats {cadenceLabel(event.series.cadence)}
        </Badge>
      )}
      {event.isPast && !archived && (
        <Badge variant="outline" className="border-hairline text-ink-muted/80">
          Past
        </Badge>
      )}
    </div>
  );
}

function EventIdentity({ event }: { event: AdminEvent }) {
  const archived = event.archivedAt !== null;

  return (
    <>
      <span
        className={cn(
          "font-display block text-base leading-snug font-bold",
          archived ? "text-ink-muted" : "text-navy",
        )}
      >
        {event.title}
      </span>
      <span className="text-ink-muted text-body-sm mt-1 block">
        {formatEventTime(event.startsAt)}
        {event.location ? ` · ${event.location}` : ""}
      </span>
      {archived && (
        <span className="text-ink-muted/80 text-body-sm mt-1 block italic">
          Hidden from members
        </span>
      )}
    </>
  );
}

function EventActions({ event }: { event: AdminEvent }) {
  const invalidate = useInvalidate();

  // Not just the list: the attendance screen reads `getById`, so it would
  // otherwise keep serving a check-in code this mutation has just revoked, and
  // archiving moves the counts in the overview strip above the table, and
  // every member total, the leaderboard and voting eligibility with it.
  const refresh = async () => {
    await Promise.all([
      invalidate(
        EventService.method.listAll,
        EventService.method.getById,
        ChapterService.method.overview,
        ChapterService.method.attendance,
        ChapterService.method.turnout,
        MemberService.method.list,
        MemberService.method.metrics,
        MemberService.method.byId,
        MemberService.method.leaderboard,
        EventService.method.home,
        EventService.method.myStats,
        EventService.method.myEvents,
        ElectionService.method.current,
      ),
      dropCache(revalidatePublicCalendar, CALENDAR_STALE),
    ]);
  };

  const toggle = useMutation(EventService.method.setCheckInEnabled, {
    onSuccess: async (updated) => {
      toast.success(
        updated.checkInEnabled ? "Check-in is open." : "Check-in is closed.",
      );
      await refresh();
    },
    onError: async (e) => {
      toast.error(errorText(e));
      await invalidate(EventService.method.listAll);
    },
  });
  const [scopeOpen, setScopeOpen] = useState(false);
  const archive = useMutation(EventService.method.setArchived, {
    onSuccess: async (updated) => {
      const { kind, message } = noticeToast(toNotice(updated.invites), {
        done:
          (updated.archivedAt ? "Event archived." : "Event restored.") +
          (updated.occurrences > 1
            ? ` ${updated.occurrences} events changed.`
            : ""),
        unit: "calendar update",
        audience: "RSVPs",
        followUp: updated.archivedAt
          ? "Tell those members it is cancelled."
          : "Tell those members it is back on.",
      });
      toast[kind](message);
      await refresh();
    },
    onError: (e) => toast.error(errorText(e)),
  });

  const archived = event.archivedAt !== null;

  // A shut door on an event that has not happened yet is the one thing in this
  // row worth a solid button. `isPast` comes from the server.
  const openingIsUrgent = !archived && !event.checkInEnabled && !event.isPast;

  const toggleLabel =
    event.isPast && !archived
      ? "Check-in ended"
      : event.checkInEnabled
        ? "Close check-in"
        : "Open check-in";
  // Every row says the same few words, so each button also says which event it
  // is for; the visible words come first, as the accessible name must start
  // with them.
  const archiveLabel = archived ? "Restore" : "Archive";

  return (
    <div className="grid grid-cols-2 gap-2 md:flex md:flex-wrap md:items-center md:justify-end md:gap-1.5">
      <Button
        asChild
        variant="outline"
        size="sm"
        className="border-hairline text-navy hover:bg-cream h-11 min-h-11 w-full rounded-md font-semibold md:h-9 md:min-h-9 md:w-auto"
      >
        <Link
          href={`/portal/admin/events/${event.id}`}
          aria-label={`Attendance for ${event.title}`}
        >
          Attendance
        </Link>
      </Button>

      {/* Disabled on an archived event because `event.checkIn` refuses one
          outright. */}
      {/* Check-in closes a day after the event starts, so a past event has
          nothing left to toggle. */}
      <Button
        size="sm"
        className="h-11 min-h-11 w-full rounded-md font-semibold md:h-9 md:min-h-9 md:w-auto"
        variant={openingIsUrgent ? "default" : "outline"}
        disabled={toggle.isPending || archived || event.isPast}
        aria-label={`${toggleLabel} for ${event.title}`}
        onClick={() =>
          toggle.mutate({ id: event.id, enabled: !event.checkInEnabled })
        }
      >
        {toggleLabel}
      </Button>

      <EventDialog
        event={event}
        trigger={
          <Button
            size="sm"
            className="text-ink-muted hover:text-navy max-md:border-hairline h-11 min-h-11 w-full rounded-md font-semibold max-md:border md:h-9 md:min-h-9 md:w-auto"
            variant="ghost"
            aria-label={`Edit ${event.title}`}
          >
            Edit
          </Button>
        }
      />

      {/* Archiving is reversible on purpose: an event with attendance is
          chapter history and must never be deletable from this screen. */}
      {event.series && (
        <>
          <ScopeDialog
            open={scopeOpen}
            onOpenChange={setScopeOpen}
            title={
              archived
                ? "Restore a repeating event"
                : "Archive a repeating event"
            }
            description={`"${event.title}" repeats ${cadenceLabel(event.series.cadence)}. ${archived ? "Restore" : "Archive"} this event only, or it and every later one? Members who RSVPed to an event that has not started are told.`}
            busy={archive.isPending}
            onChoose={(scope) => {
              archive.mutate({
                id: event.id,
                archived: !archived,
                scope: scopeEnum(scope),
              });
              setScopeOpen(false);
            }}
          />
          <Button
            size="sm"
            variant="ghost"
            className="text-ink-muted hover:bg-cream hover:text-navy max-md:border-hairline h-11 min-h-11 w-full rounded-md font-semibold max-md:border md:h-9 md:min-h-9 md:w-auto"
            disabled={archive.isPending}
            aria-label={`${archiveLabel} ${event.title}`}
            onClick={() => setScopeOpen(true)}
          >
            {archiveLabel}
          </Button>
        </>
      )}
      {!event.series && (
        <ConfirmDialog
          title={archived ? "Restore this event?" : "Archive this event?"}
          body={
            archived
              ? `"${event.title}" goes back on the members' list, its code works again, and its check-ins count toward points, the leaderboard, and voting. If it has not started yet, members who RSVPed get their calendar entry back.`
              : `"${event.title}" keeps its ${event.attendees} recorded check-ins, but members stop seeing it, its code stops working, and those check-ins stop counting toward points, the leaderboard, and voting until you restore it. If it has not started yet, members who RSVPed get a cancellation.`
          }
          action={archived ? "Yes, restore" : "Yes, archive"}
          danger={!archived}
          onConfirm={() =>
            archive.mutate({
              id: event.id,
              archived: !archived,
              scope: scopeEnum("one"),
            })
          }
        >
          <Button
            size="sm"
            variant="ghost"
            className="text-ink-muted hover:bg-cream hover:text-navy max-md:border-hairline h-11 min-h-11 w-full rounded-md font-semibold max-md:border md:h-9 md:min-h-9 md:w-auto"
            disabled={archive.isPending}
            aria-label={`${archiveLabel} ${event.title}`}
          >
            {archiveLabel}
          </Button>
        </ConfirmDialog>
      )}
    </div>
  );
}

function EventRow({ event }: { event: AdminEvent }) {
  const archived = event.archivedAt !== null;

  return (
    <TableRow
      className={cn(
        "hover:bg-cream/30 transition-colors",
        archived && "bg-cream/60 opacity-80",
      )}
    >
      <TableCell className="py-4 whitespace-normal">
        <EventIdentity event={event} />
      </TableCell>

      <TableCell className="py-4">
        <StatusBadges event={event} />
      </TableCell>

      <TableCell className="text-navy py-4 font-semibold tabular-nums">
        {event.pointsValue} pts
      </TableCell>

      <TableCell className="text-ink-muted py-4 tabular-nums">
        <span className="text-navy font-semibold">{event.attendees}</span>
        {event.maxCheckIns !== null ? ` of ${event.maxCheckIns}` : ""}
      </TableCell>

      <TableCell className="py-4 whitespace-normal">
        <EventActions event={event} />
      </TableCell>
    </TableRow>
  );
}

function EventCard({ event }: { event: AdminEvent }) {
  const archived = event.archivedAt !== null;

  return (
    <li
      className={cn(
        "border-hairline bg-paper/80 rounded-xl border p-5 shadow-xs transition",
        archived && "bg-cream/60 opacity-80",
      )}
    >
      <EventIdentity event={event} />
      <div className="mt-3 flex flex-wrap items-center gap-2">
        <StatusBadges event={event} />
        <span className="text-ink-muted text-body-sm tabular-nums">
          {event.pointsValue} pts · {event.attendees}
          {event.maxCheckIns !== null ? ` of ${event.maxCheckIns}` : ""} checked
          in
        </span>
      </div>
      <div className="border-hairline mt-4 border-t pt-3">
        <EventActions event={event} />
      </div>
    </li>
  );
}

export function AdminEvents() {
  const tableHeadingId = useId();
  const [filter, setFilter] = useState<AdminEventFilter>("Open");
  // Cap matches the procedure max so the filter still sees the chapter.
  const listing = useQuery(
    EventService.method.listAll,
    { limit: 200, offset: 0 },
    { select: listedEvents },
  );

  const allEvents = listing.data?.events ?? [];

  // `isPast` is decided server-side against the same cutoff the check-in door
  // uses, so this list never disagrees with what a member can actually enter.
  const visible = visibleEvents(allEvents, filter);

  const createAction = (
    <EventDialog
      trigger={
        <Button className="bg-navy hover:bg-navy-deep min-h-11 rounded-lg px-4 font-semibold text-white shadow-xs">
          + New event
        </Button>
      }
    />
  );

  return (
    <div>
      <div className="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
        {/* One track, four positions. */}
        <div
          role="group"
          aria-label="Filter events"
          className="ring-hairline bg-cream grid max-w-full grid-cols-4 gap-1 rounded-xl p-1 ring-1 sm:flex"
        >
          {adminEventFilters.map((option) => (
            <Button
              key={option}
              size="sm"
              variant={filter === option ? "default" : "ghost"}
              aria-pressed={filter === option}
              onClick={() => setFilter(option)}
              className={cn(
                "min-h-11 w-full shrink-0 rounded-lg px-2 text-sm font-semibold transition-all sm:min-h-9 sm:w-auto sm:px-3.5 sm:text-xs",
                filter === option
                  ? "bg-navy text-white shadow-xs"
                  : "text-ink-muted hover:bg-paper hover:text-navy",
              )}
            >
              {option}
            </Button>
          ))}
        </div>

        {createAction}
      </div>

      <div className="mt-8">
        {listing.isPending ? (
          <>
            <p className="sr-only">Loading events.</p>
            <div aria-hidden="true" className="border-hairline border-y">
              {[0, 1, 2].map((row) => (
                <div
                  key={row}
                  className="border-hairline border-b px-3 py-6 last:border-0"
                >
                  <Skeleton className="h-4 w-1/3" />
                  <Skeleton className="mt-3 h-3 w-1/2" />
                </div>
              ))}
            </div>
          </>
        ) : listing.error ? (
          <QueryError
            query={listing}
            variant="card"
            title="Could not load events."
          />
        ) : visible.length > 0 ? (
          <>
            {/* What am I looking at, and how much of it. */}
            <div className="mb-4 flex flex-wrap items-baseline justify-between gap-x-6 gap-y-1">
              <h2
                id={tableHeadingId}
                className="text-eyebrow tracking-caps text-ink-muted font-semibold uppercase"
              >
                {filter === "All" ? "All events" : `${filter} events`}
              </h2>
              <p className="text-ink-muted text-body-sm tabular-nums">
                <span className="text-navy font-semibold">
                  {visible.length}
                </span>{" "}
                of {allEvents.length} on record
              </p>
            </div>

            <ul className="mt-4 grid gap-4 md:hidden">
              {visible.map((event) => (
                <EventCard key={event.id} event={event} />
              ))}
            </ul>

            <div className="hidden md:block">
              <div className="border-hairline bg-paper/50 overflow-hidden rounded-xl border shadow-xs">
                <Table label="Events" aria-labelledby={tableHeadingId}>
                  <TableHeader className="bg-cream/40 border-hairline border-b">
                    <TableRow>
                      <TableHead className="text-ink-muted font-semibold">
                        Event
                      </TableHead>
                      <TableHead className="text-ink-muted font-semibold">
                        Status
                      </TableHead>
                      <TableHead className="text-ink-muted font-semibold">
                        Points
                      </TableHead>
                      <TableHead className="text-ink-muted font-semibold">
                        Checked in
                      </TableHead>
                      <TableHead className="text-ink-muted text-right font-semibold">
                        <span className="sr-only">Actions</span>
                      </TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {visible.map((event) => (
                      <EventRow key={event.id} event={event} />
                    ))}
                  </TableBody>
                </Table>
              </div>
            </div>
          </>
        ) : (
          <div className="border-hairline bg-cream rounded-lg border border-dashed px-6 py-14 text-center">
            <h3 className="font-display text-navy text-h3 font-bold text-balance">
              {filter === "All"
                ? "No events yet."
                : `No ${filter.toLowerCase()} events.`}
            </h3>
            <p className="text-ink-muted text-body max-w-measure mx-auto mt-3">
              {allEvents.length > 0
                ? `The other ${allEvents.length === 1 ? "event is" : `${allEvents.length} events are`} under a different filter.`
                : "Creating one generates its check-in code straight away, so it is ready to put on a screen."}
            </p>
            <div className="mt-7 flex flex-wrap justify-center gap-4">
              {allEvents.length > 0 && (
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => setFilter("All")}
                  className="border-hairline text-navy hover:bg-cream min-h-11 rounded-lg px-4 font-semibold"
                >
                  Show all events
                </Button>
              )}
              {createAction}
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
