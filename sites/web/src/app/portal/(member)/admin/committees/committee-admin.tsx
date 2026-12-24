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
import { dropCache } from "~/rpc/drop-cache";
import { errorText } from "~/rpc/errors";
import { committeeList, toCycles, type Cycles } from "~/rpc/committee";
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
            className="border-navy-deep text-navy-deep hover:bg-dino-pale group has-[:checked]:bg-navy/10 has-[:checked]:ring-navy has-[:focus-visible]:ring-ring/50 flex min-h-11 cursor-pointer items-center gap-2 rounded-full border-2 px-4 text-sm font-semibold transition has-[:disabled]:cursor-not-allowed has-[:disabled]:opacity-60 has-[:focus-visible]:ring-[3px]"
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
  const [semester, setSemester] = useState(options[0]?.id ?? "");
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
      className="border-navy-deep grid gap-4 rounded-[1.125rem] border-2 bg-white p-5 sm:grid-cols-[1fr_auto] sm:items-end"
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
  const setCommittees = useMutation(
    CommitteeService.method.setCycleCommittees,
    {
      onSuccess: async () => {
        toast.success("Committees saved.");
        await refresh();
      },
      onError: (error) => toast.error(errorText(error)),
    },
  );

  return (
    <div className="border-navy-deep rounded-[1.125rem] border-2 bg-white p-5">
      <div className="flex flex-wrap items-center gap-3">
        <Badge variant={cycle.open ? "default" : "secondary"}>
          {cycle.open ? "Open" : "Closed"}
        </Badge>
        <p className="text-ink-muted text-body-sm">
          {cycle.open ? "Closes" : "Closed"} {formatDeadline(cycle.closesAt)}
        </p>
        {readOnly && (
          <p className="text-ink-muted text-body-sm">Past cycle, read only.</p>
        )}
      </div>
      <div className="mt-4 grid">
        <CommitteePicker
          name={`committees-${cycle.id}`}
          value={cycle.committees}
          disabled={readOnly || setCommittees.isPending}
          onChange={(next) => {
            if (next.length === 0) {
              toast.error("Keep at least one committee open, or close now.");
              return;
            }
            setCommittees.mutate({
              id: cycle.id,
              committees: committeeList(next),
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
                body="Members can no longer apply or edit. You can reopen by setting a later close date."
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

  if (cycles.isPending) {
    return <Skeleton className="h-24 w-full rounded-[1.125rem]" />;
  }
  if (cycles.error) {
    return <QueryError query={cycles} />;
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
            readOnly={selected.id !== data.current && !selected.open}
          />
        </div>
      )}

      {selected ? (
        <CommitteeInbox cycle={selected.id} />
      ) : (
        <p className="text-ink-muted text-body">
          No applications yet. Open {data.currentLabel} applications above and
          members can apply from the portal.
        </p>
      )}
    </>
  );
}
