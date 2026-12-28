"use client";

import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { CommitteeService } from "@buzz/contract/gen/buzz/v1/committee_pb";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { Check } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";

import { QueryError } from "~/app/portal/_components/query-error";
import { Action } from "~/app/portal/_components/controls";
import {
  formatDeadline,
  fromLocalInputValue,
  toLocalInputValue,
} from "~/app/portal/_lib/format";
import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import { EmptyState } from "~/app/portal/_components/portal-ui";
import { livePill, panel } from "~/app/portal/_components/styles";
import { Badge } from "~/components/ui/badge";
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
import { committees, type PublicCommitteeId } from "~/data/committees";
import { previousSemester, semester as semesterOf } from "~/lib/terms";
import { cn } from "~/lib/utils";
import { dropCache } from "~/rpc/drop-cache";
import { errorText, isOutOfDate, isRefused } from "~/rpc/errors";
import {
  committeeId,
  committeeList,
  toCycles,
  type Cycles,
} from "~/rpc/committee";
import { useInvalidate } from "~/rpc/invalidate";
import { CommitteeInbox } from "./committee-inbox";
import { defaultCycle } from "./default-cycle";
import { revalidateCommitteeRecruiting } from "./revalidate-recruiting";

type Cycle = Cycles["cycles"][number];

const WEEK_MS = 7 * 24 * 60 * 60 * 1000;

function useRefresh() {
  const invalidate = useInvalidate();
  return () =>
    Promise.all([
      invalidate(CommitteeService.method.cycles, CommitteeService.method.mine),
      dropCache(
        revalidateCommitteeRecruiting,
        "The public site may take a moment to update.",
      ),
    ]);
}

const allCommittees = committees.map((committee) => committee.id);

function CommitteePicker({
  name,
  value,
  onChange,
  disabled,
}: {
  name: string;
  value: readonly string[];
  onChange: (next: PublicCommitteeId[]) => void;
  disabled?: boolean;
}) {
  const chosen = new Set(value);
  return (
    <fieldset className="grid gap-2 sm:col-span-2">
      <legend className="mb-1 text-sm font-medium">
        Taking applications for
      </legend>
      <div className="flex flex-wrap gap-2">
        {committees.map((committee) => (
          <label
            key={committee.id}
            className="border-sand text-navy-deep hover:bg-cream group has-[:checked]:bg-dino-pale has-[:focus-visible]:ring-ring/50 flex min-h-11 cursor-pointer items-center gap-2 rounded border bg-white px-3.5 text-[0.9375rem] font-bold has-[:disabled]:cursor-not-allowed has-[:disabled]:opacity-60 has-[:focus-visible]:ring-[3px]"
          >
            <input
              type="checkbox"
              name={name}
              checked={chosen.has(committee.id)}
              disabled={disabled}
              onChange={(event) =>
                onChange(
                  allCommittees.filter((id) =>
                    id === committee.id ? event.target.checked : chosen.has(id),
                  ),
                )
              }
              className="sr-only"
            />
            <Check
              aria-hidden="true"
              className="hidden size-4 group-has-[:checked]:block"
            />
            {committee.title}
          </label>
        ))}
      </div>
    </fieldset>
  );
}

function OpenCycle({ options }: { options: Cycles["openable"] }) {
  const refresh = useRefresh();
  const [closes, setCloses] = useState(() =>
    toLocalInputValue(new Date(Date.now() + 2 * WEEK_MS)),
  );
  const [picked, setPicked] = useState<PublicCommitteeId[]>(allCommittees);
  // The term the default close date falls in: late December closes in January,
  // and applicants no longer see a fall cycle once spring starts.
  const [semester, setSemester] = useState(() => {
    const term = semesterOf(fromLocalInputValue(closes));
    return (
      (options.find((option) => option.id === term) ?? options[0])?.id ?? ""
    );
  });
  const label = options.find((option) => option.id === semester)?.label ?? "";
  const open = useMutation(CommitteeService.method.openCycle, {
    onSuccess: async () => {
      toast.success(`${label} applications are open.`);
      await refresh();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  return (
    <form
      className="border-navy-deep grid gap-4 border-2 p-4 sm:grid-cols-[1fr_auto] sm:items-end sm:p-6"
      onSubmit={(event) => {
        event.preventDefault();
        open.mutate({
          semester,
          closesAt: timestampFromDate(fromLocalInputValue(closes)),
          committees: committeeList(picked),
        });
      }}
    >
      {options.length > 1 && (
        <div className="grid gap-2 sm:col-span-2">
          <Label htmlFor="cycle-semester">Semester</Label>
          <Select value={semester} onValueChange={setSemester}>
            <SelectTrigger id="cycle-semester" className="h-auto min-h-11 w-64">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {options.map((option) => (
                <SelectItem key={option.id} value={option.id}>
                  {option.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      )}
      <CommitteePicker
        name="open-committees"
        value={picked}
        onChange={setPicked}
      />
      <div className="grid gap-2">
        <Label htmlFor="cycle-closes">
          {label} applications close (Atlanta time)
        </Label>
        <Input
          id="cycle-closes"
          type="datetime-local"
          required
          value={closes}
          onChange={(event) => setCloses(event.target.value)}
          className="h-11 text-base tabular-nums"
        />
      </div>
      <Action
        type="submit"
        tone="primary"
        disabled={open.isPending || picked.length === 0}
      >
        {open.isPending ? "Opening..." : `Open ${label} applications`}
      </Action>
    </form>
  );
}

function CycleSettings({
  cycle,
  readOnly,
}: {
  cycle: Cycle;
  readOnly: boolean;
}) {
  const refresh = useRefresh();
  const [closes, setCloses] = useState(() => toLocalInputValue(cycle.closesAt));
  const update = useMutation(CommitteeService.method.setCycleCloses, {
    onSuccess: async () => {
      toast.success("Close date saved.");
      await refresh();
    },
    onError: (error) => toast.error(errorText(error)),
  });
  // What this screen last saved, shown until the cycle reads anew. A change made
  // while the read lags starts from it, not from the older set.
  const read = cycle.committees.join();
  const [saved, setSaved] = useState<{
    read: string;
    committees: PublicCommitteeId[];
  }>();
  // Dropped for good then: the cycle can come back to the set it had before.
  if (saved && saved.read !== read) setSaved(undefined);
  const offered = saved?.read === read ? saved.committees : cycle.committees;
  const setCommittees = useMutation(
    CommitteeService.method.setCycleCommittees,
    {
      onSuccess: async ({ committees: ids }) => {
        setSaved({ read, committees: ids.map(committeeId.name) });
        toast.success("Committees saved.");
        await refresh();
      },
      onError: async (error) => {
        toast.error(errorText(error));
        // Theirs, or this save when only the answer was lost.
        if (isOutOfDate(error)) await refresh();
      },
    },
  );

  return (
    <div
      className={
        cycle.open
          ? "border-navy-deep border-2 p-4 sm:p-6"
          : cn(panel, "p-4 sm:p-6")
      }
    >
      <div className="flex flex-wrap items-center gap-3">
        <Badge
          variant={cycle.open ? "default" : "secondary"}
          className={cycle.open ? livePill : undefined}
        >
          {cycle.open ? "Open" : "Closed"}
        </Badge>
        <p className="text-ink-muted text-body-sm">
          {cycle.open ? "Closes" : "Closed"} {formatDeadline(cycle.closesAt)}
        </p>
        {readOnly && (
          <p className="text-ink-muted text-body-sm">Past cycle, read only</p>
        )}
      </div>
      <div className="mt-4 grid">
        <CommitteePicker
          name={`committees-${cycle.id}`}
          value={offered}
          disabled={readOnly || setCommittees.isPending}
          onChange={(next) => {
            if (next.length === 0) {
              toast.error("Keep at least one committee open, or close now.");
              return;
            }
            setCommittees.mutate({
              id: cycle.id,
              committees: committeeList(next),
              opened: committeeList(offered),
            });
          }}
        />
      </div>
      {!readOnly && (
        <form
          className="mt-4 grid gap-4 sm:grid-cols-[1fr_auto] sm:items-end"
          onSubmit={(event) => {
            event.preventDefault();
            update.mutate({
              id: cycle.id,
              closesAt: timestampFromDate(fromLocalInputValue(closes)),
            });
          }}
        >
          <div className="grid gap-2">
            <Label htmlFor={`closes-${cycle.id}`}>
              Close date (Atlanta time)
            </Label>
            <Input
              id={`closes-${cycle.id}`}
              type="datetime-local"
              required
              value={closes}
              onChange={(event) => setCloses(event.target.value)}
              className="h-11 text-base tabular-nums"
            />
          </div>
          <div className="flex flex-wrap gap-2">
            <Action type="submit" tone="primary" disabled={update.isPending}>
              Save date
            </Action>
            {cycle.open && (
              <ConfirmDialog
                title={`Close ${cycle.label} applications now?`}
                body="Members can no longer apply or edit. Set a later close date to reopen."
                action="Close applications"
                danger
                onConfirm={() =>
                  update.mutate({
                    id: cycle.id,
                    closesAt: timestampFromDate(new Date()),
                  })
                }
              >
                <Action tone="danger" disabled={update.isPending}>
                  Close now
                </Action>
              </ConfirmDialog>
            )}
          </div>
        </form>
      )}
    </div>
  );
}

export function CommitteeAdmin() {
  const cycles = useQuery(
    CommitteeService.method.cycles,
    {},
    { select: toCycles },
  );
  const [picked, setPicked] = useState<string | null>(null);
  const [thisSemester] = useState(() => semesterOf(new Date()));

  if (cycles.isPending) {
    return <Skeleton className="h-24 w-full rounded" />;
  }
  if (cycles.data === undefined || isRefused(cycles.error)) {
    return <QueryError query={cycles} variant="card" />;
  }

  const data = cycles.data;
  const selectedId = picked ?? defaultCycle(data);
  const selected = data.cycles.find((cycle) => cycle.id === selectedId);
  const anyOpen = data.cycles.some((cycle) => cycle.open);

  return (
    <>
      {data.cycles.length > 0 && (
        <div className="mb-6 flex flex-wrap items-center gap-3">
          <Label htmlFor="committee-cycle">Cycle</Label>
          <Select value={selectedId} onValueChange={setPicked}>
            <SelectTrigger
              id="committee-cycle"
              className="h-auto min-h-11 w-64"
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {data.cycles.map((cycle) => (
                <SelectItem key={cycle.id} value={cycle.id}>
                  {cycle.label} · {cycle.applications}{" "}
                  {cycle.applications === 1 ? "application" : "applications"}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      )}

      {!anyOpen && data.openable.length > 0 && (
        <div className="mb-8">
          <OpenCycle options={data.openable} />
        </div>
      )}

      {selected && (
        <div className="mb-8">
          {/* react-doctor-disable-next-line react-doctor/no-random-key -- key is the cycle id plus its closesAt timestamp, stable per render */}
          <CycleSettings
            key={`${selected.id}:${new Date(selected.closesAt).getTime()}`}
            cycle={selected}
            // Next semester's cycle can close before it starts, and reopens. It
            // is then current, and with nothing open this semester's reopens too.
            readOnly={
              !selected.open &&
              selected.id !== data.current &&
              previousSemester(selected.id) !== data.current &&
              (anyOpen || selected.id !== thisSemester)
            }
          />
        </div>
      )}

      {selected ? (
        <CommitteeInbox cycle={selected.id} />
      ) : (
        <EmptyState title="No applications yet" headingLevel="h2" />
      )}
    </>
  );
}
