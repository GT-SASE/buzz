"use client";

import { ChapterService } from "@buzz/contract/gen/buzz/v1/chapter_pb";
import { ElectionService } from "@buzz/contract/gen/buzz/v1/election_pb";
import { EventService } from "@buzz/contract/gen/buzz/v1/event_pb";
import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";
import {
  useInfiniteQuery,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { Plus, QrCode } from "lucide-react";
import Link from "next/link";
import { useId, useRef, useState } from "react";
import { toast } from "sonner";

import { PageTitle } from "~/app/portal/_components/page-title";
import { QueryError } from "~/app/portal/_components/query-error";
import {
  formatClock,
  formatDay,
  formatEventTime,
  fromLocalInputValue,
  toLocalInputValue,
} from "~/app/portal/_lib/format";
import { noticeToast } from "~/app/portal/_lib/notice";
import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import { fitAboveKeyboard } from "~/app/portal/_components/fit-above-keyboard";
import { MoreActions } from "~/app/portal/_components/more-actions";
import {
  choice,
  display,
  emptyPanel,
  openSquare,
  page,
  ruledList,
  sectionTitle,
} from "~/app/portal/_components/styles";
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
import { Textarea } from "~/components/ui/textarea";
import { focusIfLost } from "~/lib/focus";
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
import {
  errorText,
  isConflict,
  isOutOfDate,
  isRefused,
  isRetryable,
} from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";
import { revalidatePublicCalendar } from "./revalidate-calendar";
import {
  adminEventFilters,
  groupEvents,
  visibleEvents,
  type AdminEventFilter,
} from "./visible-events";

const CALENDAR_STALE = "The public calendar may take a moment to update.";

type AdminEvent = ListedEvent;

/** The most Go gives in one `listAll`. */
const PAGE = 200;

/**
 * What a row asks of the list, which outlives it: a refetch can move an event
 * to another group, and the row it was in unmounts.
 */
type ListActions = {
  onEdit: (event: AdminEvent, button: HTMLElement) => void;
  onToggled: (id: string, enabled: boolean) => void;
  /** The check-in last opened or closed from this page. */
  toggled: { id: string; enabled: boolean } | null;
  onArrived: (heading: HTMLElement | null) => void;
};

const headingOf = (id: string) => `admin-event-${id}`;

/**
 * A row's heading. Once the list shows the check-in opened or closed, it takes
 * focus if the button that did it is gone.
 */
function headingProps(event: AdminEvent, { toggled, onArrived }: ListActions) {
  const arrived =
    toggled?.id === event.id && toggled.enabled === event.checkInEnabled;
  return {
    id: headingOf(event.id),
    tabIndex: -1,
    ref: arrived ? onArrived : undefined,
  };
}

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
          <DialogTitle className="text-h3">{title}</DialogTitle>
          <DialogDescription>{description}</DialogDescription>
        </DialogHeader>
        <div className="grid gap-3">
          <Button
            type="button"
            variant="outline"
            disabled={busy}
            onClick={() => onChoose("one")}
            className="min-h-11 justify-start"
          >
            Only this event
          </Button>
          <Button
            type="button"
            disabled={busy}
            onClick={() => onChoose("future")}
            className="min-h-11 justify-start"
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

const trimmed = (value: string | null) => {
  const words = value?.trim() ?? "";
  return words === "" ? undefined : words;
};

/** What the form was opened with, read as `readValues` reads it. */
const openedFields = (event: AdminEvent) =>
  eventFields({
    title: event.title.trim(),
    startsAt: event.startsAt,
    pointsValue: event.pointsValue,
    location: trimmed(event.location),
    description: trimmed(event.description),
    maxCheckIns: event.maxCheckIns,
  });

function readValues(form: HTMLFormElement, openedStart?: Date): FormValues {
  const data = new FormData(form);
  const capacity = text(data.get("maxCheckIns"));
  const description = text(data.get("description"));
  const location = text(data.get("location"));
  const startsAt = text(data.get("startsAt"));

  return {
    title: text(data.get("title")),
    // A time left alone keeps its seconds, so it does not read as changed.
    startsAt:
      openedStart && startsAt === toLocalInputValue(openedStart)
        ? openedStart
        : fromLocalInputValue(startsAt),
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
    onError: async (e) => {
      toast.error(errorText(e));
      // The form stays as typed; opening it again shows what is saved: the
      // other change, or this one when only its answer was lost.
      if (isOutOfDate(e)) {
        await invalidate(EventService.method.listAll);
      }
    },
  });

  // Saves of this form with no answer, newest last: any of them may have landed.
  const unanswered = useRef<
    { saveId: string; sent: ReturnType<typeof eventFields> }[]
  >([]);
  // A save sent again keeps its id and list, so Go knows it.
  const lastSave = useRef({
    key: "",
    id: "",
    earlier: [] as typeof unanswered.current,
  });
  const save = (values: FormValues, scope: Scope) => {
    if (!event) return;
    const key = JSON.stringify([values, scope]);
    if (lastSave.current.key !== key) {
      lastSave.current = {
        key,
        id: crypto.randomUUID(),
        earlier: unanswered.current.slice(-5),
      };
    }
    const { id: saveId, earlier } = lastSave.current;
    const sent = eventFields(values);
    update.mutate(
      {
        ...sent,
        opened: openedFields(event),
        id: event.id,
        scope: scopeEnum(scope),
        saveId,
        earlierSaves: earlier,
      },
      {
        onError: (e) => {
          // A refusal is an answer: that save did not land.
          if (isConflict(e) || !isRetryable(e)) return;
          if (unanswered.current.every((other) => other.saveId !== saveId)) {
            unanswered.current.push({ saveId, sent });
          }
        },
      },
    );
  };

  const busy = create.isPending || update.isPending;

  return (
    <form
      className="grid gap-5"
      onSubmit={(submitEvent) => {
        submitEvent.preventDefault();
        const read = readValues(submitEvent.currentTarget, event?.startsAt);
        if (event) {
          if (event.series) setPending(read);
          else save(read, "one");
          return;
        }
        const { repeatCount, repeatUntil, ...values } = read;
        if (cadence === "none") {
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
          if (!pending) return;
          save(pending, scope);
          setPending(null);
        }}
      />
      <div className="portal-sheet-body grid gap-5">
        <div className="grid gap-2">
          <Label htmlFor="title">Event title</Label>
          <Input
            id="title"
            name="title"
            required
            maxLength={200}
            defaultValue={event?.title ?? ""}
            className="text-base font-extrabold"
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
              defaultValue={
                event ? toLocalInputValue(event.startsAt) : undefined
              }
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
                Extra RSVPs go on a waitlist. Raising this moves people off it
                in order.
              </p>
            </div>
          )}
        </div>

        {!event && (
          <div className="bg-cream grid gap-5 rounded p-4 sm:grid-cols-2">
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
                  Each has its own check-in and RSVPs. Same time of day, at most
                  26.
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
      </div>

      <DialogFooter className="portal-sheet-foot mt-2 gap-2 sm:gap-2">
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

/** Create and edit share one dialog. */
function EventDialog({
  event,
  trigger,
  open,
  onOpenChange,
  onCloseAutoFocus,
}: {
  event?: AdminEvent;
  /** The button that opens it. The list opens an edit itself. */
  trigger?: React.ReactNode;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCloseAutoFocus?: (closing: Event) => void;
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      {trigger && <DialogTrigger asChild>{trigger}</DialogTrigger>}
      <DialogContent
        ref={fitAboveKeyboard}
        onCloseAutoFocus={onCloseAutoFocus}
        // A stray click outside must not throw away a half-typed event.
        onInteractOutside={(outside) => outside.preventDefault()}
        className="portal-sheet max-h-[85vh] overflow-y-auto sm:max-w-2xl"
      >
        <DialogHeader>
          <DialogTitle className="text-h3">
            {event ? "Edit event" : "New event"}
          </DialogTitle>
          <DialogDescription>
            {event
              ? "New points apply to later check-ins only."
              : "Check-in opens two hours before the start."}
          </DialogDescription>
        </DialogHeader>
        <EventForm event={event} onDone={() => onOpenChange(false)} />
      </DialogContent>
    </Dialog>
  );
}

const pointsLabel = (points: number) =>
  `${points} ${points === 1 ? "point" : "points"}`;

/** What an event says beyond its date, title and count. */
function Marks({ event }: { event: AdminEvent }) {
  const archived = event.archivedAt !== null;
  const full =
    event.maxCheckIns !== null && event.attendees >= event.maxCheckIns;
  const waiting = !archived && event.checkInEnabled && event.notYetOpen;

  if (!archived && !waiting && !full && !event.series) return null;
  return (
    <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
      {archived && (
        <>
          <Badge variant="secondary">Archived</Badge>
          <span className="text-ink-muted text-sm">Hidden from members</span>
        </>
      )}
      {waiting && (
        <Badge variant="outline">Opens {formatEventTime(event.opensAt)}</Badge>
      )}
      {full && <Badge variant="destructive">At capacity</Badge>}
      {event.series && (
        <Badge variant="outline">
          Repeats {cadenceLabel(event.series.cadence)}
        </Badge>
      )}
    </div>
  );
}

/** The three weights an event's control takes, by where it sits. */
const looks = {
  main: { variant: "default", className: "h-11 min-h-11 w-full" },
  second: {
    variant: "outline",
    className: "border-navy text-navy h-11 min-h-11 w-full",
  },
  menu: {
    variant: "ghost",
    className: "text-navy h-11 min-h-11 w-full justify-start px-3",
  },
} as const;

/**
 * The block of an open event leads with Attendance and Close check-in. A row
 * leads with one button: Open check-in while it is shut and still to come,
 * Attendance otherwise. The rest is behind "...".
 */
function EventActions({
  event,
  actions,
  block,
}: {
  event: AdminEvent;
  actions: ListActions;
  block?: boolean;
}) {
  const invalidate = useInvalidate();

  // Not just the list: the attendance screen reads `getById`, so it would
  // otherwise keep serving a check-in code this mutation has just revoked, and
  // archiving moves the counts in the figures above the list, and every member
  // total, the leaderboard and voting eligibility with it.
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
        !updated.checkInEnabled
          ? "Check-in is closed."
          : event.notYetOpen
            ? `Check-in opens ${formatEventTime(event.opensAt)}.`
            : "Check-in is open.",
      );
      actions.onToggled(event.id, updated.checkInEnabled);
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
  // `event.checkIn` refuses an archived event, and check-in closes a day after
  // the start (`isPast`, from the server), so neither has a door to work.
  const hasDoor = !archived && !event.isPast;
  const opensFirst = hasDoor && !event.checkInEnabled;

  const toggleLabel = event.checkInEnabled ? "Close check-in" : "Open check-in";
  // Every event says the same few words, so each button also says which event
  // it is for; the visible words come first, as the accessible name must start
  // with them.
  const archiveLabel = archived ? "Restore" : "Archive";
  const archiveClass = cn(
    looks.menu.className,
    !archived && "text-destructive hover:text-destructive",
  );

  const attendance = (
    <Button asChild {...looks[block ? "main" : opensFirst ? "menu" : "second"]}>
      <Link
        href={`/portal/admin/events/${event.id}`}
        aria-label={`Attendance for ${event.title}`}
      >
        Attendance
      </Link>
    </Button>
  );

  const door = hasDoor && (
    <Button
      {...looks[block || opensFirst ? "second" : "menu"]}
      disabled={toggle.isPending}
      aria-label={`${toggleLabel} for ${event.title}`}
      onClick={() =>
        toggle.mutate({ id: event.id, enabled: !event.checkInEnabled })
      }
    >
      {toggleLabel}
    </Button>
  );

  const edit = (
    <Button
      {...looks.menu}
      aria-label={`Edit ${event.title}`}
      onClick={(click) => actions.onEdit(event, click.currentTarget)}
    >
      Edit
    </Button>
  );

  /* Archiving is reversible on purpose: an event with attendance is chapter
     history and must never be deletable from this screen. */
  const archiving = event.series ? (
    <>
      <ScopeDialog
        open={scopeOpen}
        onOpenChange={setScopeOpen}
        title={
          archived ? "Restore a repeating event" : "Archive a repeating event"
        }
        description={`"${event.title}" repeats ${cadenceLabel(event.series.cadence)}. Members who RSVPed to an event that has not started are told.`}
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
        variant="ghost"
        className={archiveClass}
        disabled={archive.isPending}
        aria-label={`${archiveLabel} ${event.title}`}
        onClick={() => setScopeOpen(true)}
      >
        {archiveLabel}
      </Button>
    </>
  ) : (
    <ConfirmDialog
      title={archived ? "Restore this event?" : "Archive this event?"}
      body={
        archived
          ? `Members see "${event.title}" again, its code works, and its check-ins count toward points and voting. If it has not started, members who RSVPed get their calendar entry back.`
          : `Members stop seeing "${event.title}", its code stops working, and its ${event.attendees} check-ins stop counting toward points and voting until you restore it. If it has not started, members who RSVPed get a cancellation.`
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
        variant="ghost"
        className={archiveClass}
        disabled={archive.isPending}
        aria-label={`${archiveLabel} ${event.title}`}
      >
        {archiveLabel}
      </Button>
    </ConfirmDialog>
  );

  return (
    <MoreActions
      label={`More for ${event.title}`}
      className="items-start"
      primary={
        block ? (
          <div className="grid gap-2.5">
            {attendance}
            {door}
          </div>
        ) : opensFirst ? (
          door
        ) : (
          attendance
        )
      }
    >
      {!block && (opensFirst ? attendance : door)}
      {edit}
      {archiving}
    </MoreActions>
  );
}

/** An event whose check-in is open now: the page's one outlined block. */
function OpenEvent({
  event,
  actions,
}: {
  event: AdminEvent;
  actions: ListActions;
}) {
  return (
    <section
      aria-labelledby={headingOf(event.id)}
      className="border-navy-deep grid gap-4 border-2 p-4 @2xl:grid-cols-[minmax(0,1fr)_auto_16rem] @2xl:items-center @2xl:gap-8 @2xl:p-6"
    >
      <div className="min-w-0">
        <p className="text-navy-deep flex items-center gap-2 text-sm font-extrabold">
          <span aria-hidden="true" className={openSquare} />
          Check-in open
        </p>
        <h2
          {...headingProps(event, actions)}
          className={cn(
            display,
            "mt-2 text-2xl leading-tight break-words @2xl:text-3xl",
          )}
        >
          {event.title}
        </h2>
        <p className="text-ink-muted mt-1 text-[0.9375rem]">
          {[
            formatEventTime(event.startsAt),
            event.location,
            pointsLabel(event.pointsValue),
          ]
            .filter(Boolean)
            .join(", ")}
        </p>
        <Marks event={event} />
      </div>

      <p className="text-ink-muted flex items-baseline gap-2 @2xl:block @2xl:text-center">
        <span
          className={cn(
            display,
            "text-5xl leading-none @2xl:block @2xl:text-[5.25rem] @2xl:leading-[0.85]",
          )}
        >
          {event.attendees}
        </span>{" "}
        <span>
          checked in
          {event.maxCheckIns !== null ? ` of ${event.maxCheckIns}` : ""}
        </span>
      </p>

      <EventActions event={event} actions={actions} block />
    </section>
  );
}

/** Date, title, count, button. It stacks where the page is narrow. */
function EventRow({
  event,
  actions,
}: {
  event: AdminEvent;
  actions: ListActions;
}) {
  const past = event.isPast;

  return (
    <li className="grid gap-x-4 gap-y-2 py-3 @2xl:grid-cols-[9.5rem_minmax(0,1fr)_5rem_13rem] @2xl:items-center @4xl:grid-cols-[9.5rem_minmax(0,1fr)_5.5rem_6rem_14rem]">
      <p className="text-sm">
        <span className="text-navy-deep font-extrabold">
          {formatDay(event.startsAt)}
        </span>
        {!past && (
          <span className="text-ink-muted ml-2 @2xl:ml-0 @2xl:block">
            {formatClock(event.startsAt)}
          </span>
        )}
        <span className="text-ink-muted @2xl:hidden">, </span>
        <span className="text-ink-muted @2xl:block @4xl:hidden">
          {pointsLabel(event.pointsValue)}
        </span>
      </p>

      <div className="min-w-0">
        <h3
          {...headingProps(event, actions)}
          className={cn(
            "leading-snug font-extrabold break-words",
            past ? "text-[0.9375rem]" : "text-[1.0625rem]",
            event.archivedAt !== null ? "text-ink-muted" : "text-navy-deep",
          )}
        >
          {event.title}
        </h3>
        {event.location && (
          <p className="text-ink-muted text-sm">{event.location}</p>
        )}
        <Marks event={event} />
      </div>

      <p className="text-ink-muted hidden text-sm @4xl:block">
        {pointsLabel(event.pointsValue)}
      </p>

      <p className="text-ink-muted text-sm tabular-nums">
        <span className={cn(display, past ? "text-lg" : "text-2xl")}>
          {event.attendees}
        </span>
        {event.maxCheckIns !== null ? ` of ${event.maxCheckIns}` : ""}
        <span className="@2xl:sr-only"> checked in</span>
      </p>

      <EventActions event={event} actions={actions} />
    </li>
  );
}

function EventGroup({
  title,
  events,
  actions,
}: {
  title: string;
  events: AdminEvent[];
  actions: ListActions;
}) {
  const headingId = useId();
  if (events.length === 0) return null;

  return (
    <div className="mt-6">
      <h2 id={headingId} className={cn(sectionTitle, "mb-2")}>
        {title}
      </h2>
      <ul aria-labelledby={headingId} className={ruledList}>
        {events.map((event) => (
          <EventRow key={event.id} event={event} actions={actions} />
        ))}
      </ul>
    </div>
  );
}

const views = [
  { id: "schedule", label: "Schedule" },
  { id: "turnout", label: "Turnout" },
] as const;

export function AdminEvents({
  figures,
  turnout,
}: {
  /** The chapter's figures. They load on their own and never hold the list. */
  figures?: React.ReactNode;
  /** Attendance over time, shown in place of the list. */
  turnout?: React.ReactNode;
}) {
  const [view, setView] = useState<(typeof views)[number]["id"]>("schedule");
  const [filter, setFilter] = useState<AdminEventFilter>("Open");
  // The first page is the one the server prefetches.
  const listing = useQuery(
    EventService.method.listAll,
    { limit: PAGE, offset: 0 },
    { select: listedEvents },
  );
  const [showOlder, setShowOlder] = useState(false);
  const older = useInfiniteQuery(
    EventService.method.listAll,
    { limit: PAGE, offset: PAGE },
    {
      enabled: showOlder,
      pageParamKey: "offset",
      getNextPageParam: (last, pages) => {
        const next = PAGE * (pages.length + 1);
        return next < last.total ? next : undefined;
      },
    },
  );

  const olderEvents =
    older.data?.pages.flatMap((answer) => listedEvents(answer).events) ?? [];
  // By id: an event made between two reads shifts the pages by one.
  const allEvents = [
    ...new Map(
      [...(listing.data?.events ?? []), ...olderEvents].map((event) => [
        event.id,
        event,
      ]),
    ).values(),
  ];
  const total = listing.data?.total ?? 0;
  const moreToLoad = showOlder && older.data ? older.hasNextPage : total > PAGE;

  // `isPast` is decided server-side against the same cutoff the check-in door
  // uses, so this list never disagrees with what a member can actually enter.
  const visible = visibleEvents(allEvents, filter);
  const groups = groupEvents(visible);

  const [creating, setCreating] = useState(false);
  // The edit dialog lives here and not in a row, so what has been typed stays
  // when a refetch moves the event to another group.
  const [editing, setEditing] = useState<{
    event: AdminEvent;
    open: boolean;
  } | null>(null);
  const [toggled, setToggled] = useState<ListActions["toggled"]>(null);
  const editButton = useRef<HTMLElement | null>(null);

  const actions: ListActions = {
    toggled,
    onToggled: (id, enabled) => {
      setToggled({ id, enabled });
      // Upcoming leaves out an open event; Open shows it first.
      if (enabled && filter === "Upcoming") setFilter("Open");
    },
    // Once only, so a later remount of the heading leaves focus alone.
    onArrived: (heading) => {
      if (!heading) return;
      focusIfLost(heading);
      setToggled(null);
    },
    onEdit: (event, button) => {
      editButton.current = button;
      setEditing({ event, open: true });
    },
  };

  function showOnly(next: AdminEventFilter) {
    setFilter(next);
    setToggled(null);
  }

  // With no trigger the dialog cannot hand focus back by itself: to the Edit
  // button, or to the event's heading when that row is gone.
  function returnFocus(closing: Event) {
    closing.preventDefault();
    const button = editButton.current;
    if (button?.isConnected && !button.closest("[hidden]")) button.focus();
    else if (editing) {
      document.getElementById(headingOf(editing.event.id))?.focus();
    }
  }

  return (
    <div className={page}>
      <PageTitle
        title="Events"
        aside={
          <div className="flex flex-wrap gap-2.5">
            <Button
              asChild
              variant="outline"
              className="border-navy text-navy min-h-11 flex-1 sm:flex-none"
            >
              <Link href="/portal/check-in">
                <QrCode aria-hidden="true" className="size-5" />
                Scan to check in
              </Link>
            </Button>
            <EventDialog
              open={creating}
              onOpenChange={setCreating}
              trigger={
                <Button className="min-h-11 flex-1 px-4 sm:flex-none">
                  <Plus aria-hidden="true" className="size-5" />
                  New event
                </Button>
              }
            />
          </div>
        }
      />

      {figures && <div className="mt-5">{figures}</div>}

      <div className="mt-5 flex flex-wrap items-center justify-between gap-x-6 gap-y-2">
        <div role="group" aria-label="Events view" className="flex gap-1">
          {views.map((option) => (
            <button
              key={option.id}
              type="button"
              aria-pressed={view === option.id}
              onClick={() => setView(option.id)}
              className={choice}
            >
              {option.label}
            </button>
          ))}
        </div>
        {view === "schedule" && (
          <div
            role="group"
            aria-label="Filter events"
            className="flex w-full gap-0.5 sm:w-auto sm:gap-1"
          >
            {adminEventFilters.map((option) => (
              <button
                key={option}
                type="button"
                aria-pressed={filter === option}
                onClick={() => showOnly(option)}
                // All five on one phone row.
                className={cn(
                  choice,
                  "flex-auto px-1.5 text-sm sm:flex-none sm:px-3.5 sm:text-[0.9375rem]",
                )}
              >
                {option}
              </button>
            ))}
          </div>
        )}
      </div>

      <div hidden={view !== "schedule"} className="@container mt-4">
        {listing.isPending ? (
          <>
            <p className="sr-only">Loading events.</p>
            <div aria-hidden="true" className={ruledList}>
              {[0, 1, 2].map((row) => (
                <div key={row} className="flex items-center gap-4 py-4">
                  <Skeleton className="h-4 w-20 rounded" />
                  <Skeleton className="h-4 flex-1 rounded" />
                  <Skeleton className="h-11 w-32 rounded" />
                </div>
              ))}
            </div>
          </>
        ) : listing.data === undefined || isRefused(listing.error) ? (
          <QueryError
            query={listing}
            variant="card"
            title="Could not load events."
          />
        ) : visible.length > 0 ? (
          <>
            <div className="grid gap-3 empty:hidden">
              {groups.open.map((event) => (
                <OpenEvent key={event.id} event={event} actions={actions} />
              ))}
            </div>
            <EventGroup
              title="Upcoming"
              events={groups.upcoming}
              actions={actions}
            />
            <EventGroup title="Past" events={groups.past} actions={actions} />
            <p className="text-ink-muted mt-3 text-sm tabular-nums">
              {visible.length} of {total} on record
            </p>
          </>
        ) : (
          <div className={emptyPanel}>
            <h2 className={cn(sectionTitle, "text-balance")}>
              {filter === "All"
                ? "No events yet."
                : `No ${filter.toLowerCase()} events.`}
            </h2>
            {allEvents.length > 0 && (
              <Button
                type="button"
                variant="outline"
                onClick={() => showOnly("All")}
                className="mt-6 min-h-11 px-4"
              >
                Show all events
              </Button>
            )}
          </div>
        )}
        {older.error && <QueryError query={older} className="mt-4" />}
        {moreToLoad && (
          <Button
            type="button"
            variant="outline"
            disabled={older.isFetching}
            onClick={() => {
              if (showOlder) void older.fetchNextPage();
              else setShowOlder(true);
            }}
            className="mt-4 min-h-11 px-4"
          >
            {older.isFetching ? "Loading..." : "Show older events"}
          </Button>
        )}
      </div>

      {/* Kept mounted, so the chosen window survives a look at the schedule. */}
      <div hidden={view !== "turnout"}>{turnout}</div>

      {editing && (
        <EventDialog
          key={editing.event.id}
          event={editing.event}
          open={editing.open}
          onOpenChange={(open) => setEditing({ ...editing, open })}
          onCloseAutoFocus={returnFocus}
        />
      )}
    </div>
  );
}
