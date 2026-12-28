"use client";

import { ElectionService } from "@buzz/contract/gen/buzz/v1/election_pb";
import {
  callUnaryMethod,
  useMutation,
  useTransport,
} from "@connectrpc/connect-query";
import { useState } from "react";
import { toast } from "sonner";

import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import { Action } from "~/app/portal/_components/controls";
import { downloadCsv, toCsv } from "~/app/portal/_lib/csv";
import {
  formatDeadline,
  fromLocalInputValue,
  toLocalInputValue,
} from "~/app/portal/_lib/format";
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
  closesAtField,
  opensAtField,
  tallyRows,
  type AdminElection,
} from "~/rpc/elections";
import { errorText } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";

type Election = AdminElection;

export const text = (value: FormDataEntryValue | null) =>
  typeof value === "string" ? value : "";

export function useRefresh() {
  const invalidate = useInvalidate();
  return () =>
    invalidate(ElectionService.method.list, ElectionService.method.years);
}

/** The schedule inputs: Atlanta wall-clock times, blank for "flip by hand". */
export function ScheduleFields({
  idPrefix,
  defaults,
  only,
}: {
  idPrefix: string;
  defaults?: {
    opensAt: Date | null;
    closesAt: Date | null;
    minCheckIns: number;
  };
  /** While voting, only the closing time can change. */
  only?: "closesAt";
}) {
  return (
    <>
      {only !== "closesAt" && (
        <div className="grid gap-2">
          <Label htmlFor={`${idPrefix}-opens`}>
            Voting opens (Atlanta time, optional)
          </Label>
          <Input
            id={`${idPrefix}-opens`}
            name="opensAt"
            type="datetime-local"
            defaultValue={
              defaults?.opensAt ? toLocalInputValue(defaults.opensAt) : ""
            }
            className="text-base"
          />
        </div>
      )}
      <div className="grid gap-2">
        <Label htmlFor={`${idPrefix}-closes`}>
          Voting closes (Atlanta time, optional)
        </Label>
        <Input
          id={`${idPrefix}-closes`}
          name="closesAt"
          type="datetime-local"
          defaultValue={
            defaults?.closesAt ? toLocalInputValue(defaults.closesAt) : ""
          }
          className="text-base"
        />
        <p className="text-ink-muted text-body-sm">
          Leave blank to open and close by hand.
        </p>
      </div>
      {only !== "closesAt" && (
        <div className="grid gap-2">
          <Label htmlFor={`${idPrefix}-min`}>
            Check-ins needed to vote this school year
          </Label>
          <Input
            id={`${idPrefix}-min`}
            name="minCheckIns"
            type="number"
            min={1}
            max={50}
            required
            defaultValue={defaults?.minCheckIns ?? 1}
            className="text-base"
          />
          <p className="text-ink-muted text-body-sm">
            The voter list is frozen when voting opens. Archived events do not
            count.
          </p>
        </div>
      )}
    </>
  );
}

export function readSchedule(data: FormData) {
  const when = (name: string) => {
    const value = text(data.get(name));
    return value ? fromLocalInputValue(value) : null;
  };
  const min = Number(text(data.get("minCheckIns")));
  return {
    opensAt: when("opensAt"),
    closesAt: when("closesAt"),
    ...(Number.isInteger(min) && min > 0 ? { minCheckIns: min } : {}),
  };
}

/** To check before voting opens, after which the number of winners is locked. */
export function WinnersToCheck({
  positions,
}: {
  positions: AdminElection["positions"];
}) {
  const several = positions.filter((position) => position.seats > 1);
  if (several.length === 0) {
    return <span className="mt-2 block">Every position has one winner.</span>;
  }
  return several.map((position) => (
    <span key={position.id} className="mt-2 block font-bold wrap-anywhere">
      {position.title}: {position.seats} winners
    </span>
  ));
}

export function ScheduleDialog({
  election,
  disabled,
}: {
  election: Election;
  disabled: boolean;
}) {
  const refresh = useRefresh();
  const [open, setOpen] = useState(false);
  // The schedule as the dialog opened with it: a save sends only what differs.
  const [opened, setOpened] = useState(election);
  const configure = useMutation(ElectionService.method.configure, {
    onSuccess: async () => {
      toast.success("Schedule saved.");
      setOpen(false);
      await refresh();
    },
    onError: (error) => toast.error(errorText(error)),
  });
  const voting = election.phase === "voting";

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (next) setOpened(election);
        setOpen(next);
      }}
    >
      <DialogTrigger asChild>
        <Action tone="quiet" disabled={disabled}>
          {voting ? "Change closing time" : "Schedule and eligibility"}
        </Action>
      </DialogTrigger>
      <DialogContent
        // A stray click outside must not throw away a half-typed schedule.
        onInteractOutside={(outside) => outside.preventDefault()}
        className="max-h-[85dvh] overflow-y-auto"
      >
        <DialogHeader>
          <DialogTitle>
            {voting ? "Closing time" : "Schedule and eligibility"}
          </DialogTitle>
          <DialogDescription>
            Once voting opens, only the closing time can change.
          </DialogDescription>
        </DialogHeader>
        {!voting && (
          <p className="text-body-sm">
            <WinnersToCheck positions={election.positions} />
          </p>
        )}
        <form
          className="grid gap-5"
          onSubmit={(event) => {
            event.preventDefault();
            const form = new FormData(event.currentTarget);
            const data = readSchedule(form);
            const retyped = (name: string, was: Date | null) =>
              text(form.get(name)) !== (was ? toLocalInputValue(was) : "");
            const changes = {
              ...(retyped("closesAt", opened.closesAt)
                ? closesAtField(data.closesAt)
                : {}),
              ...(!voting && retyped("opensAt", opened.opensAt)
                ? opensAtField(data.opensAt)
                : {}),
              ...(!voting && data.minCheckIns !== opened.minCheckIns
                ? { minCheckIns: data.minCheckIns }
                : {}),
            };
            if (Object.keys(changes).length === 0) {
              setOpen(false);
              return;
            }
            configure.mutate({ electionId: election.id, ...changes });
          }}
        >
          <ScheduleFields
            idPrefix={`schedule-${election.id}`}
            defaults={opened}
            only={voting ? "closesAt" : undefined}
          />
          <DialogFooter className="gap-2 sm:gap-2">
            <DialogClose asChild>
              <Action tone="quiet" type="button">
                Cancel
              </Action>
            </DialogClose>
            <Action tone="primary" type="submit" disabled={configure.isPending}>
              {configure.isPending ? "Saving..." : "Save schedule"}
            </Action>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** Go holds a position to these: ElectionServiceAddPositionRequest.seats. */
const isSeatCount = (n: number) => Number.isInteger(n) && n >= 1 && n <= 10;

function SeatsField(
  props: React.ComponentProps<typeof Input> & { id: string },
) {
  return (
    <div className="grid w-28 gap-1">
      <Label htmlFor={props.id} className="text-body-sm">
        How many people win?
      </Label>
      <Input
        type="number"
        inputMode="numeric"
        min={1}
        max={10}
        required
        className="text-base"
        {...props}
      />
    </div>
  );
}

function PositionRow({
  position,
  last,
}: {
  position: Election["positions"][number];
  last: boolean;
}) {
  const refresh = useRefresh();
  const onError = (error: unknown) => toast.error(errorText(error));
  const [title, setTitle] = useState(position.title);
  const [seats, setSeats] = useState(String(position.seats));
  const rename = useMutation(ElectionService.method.renamePosition, {
    onSuccess: async () => {
      toast.success("Position saved.");
      await refresh();
    },
    onError,
  });
  const remove = useMutation(ElectionService.method.removePosition, {
    onSuccess: async () => {
      toast.success("Position removed.");
      await refresh();
    },
    onError,
  });
  const busy = rename.isPending || remove.isPending;
  const winners = Number(seats);
  const unchanged =
    title.trim() === position.title && winners === position.seats;

  return (
    <li className="flex flex-wrap items-end gap-2">
      <Input
        aria-label={`Name of ${position.title}`}
        value={title}
        maxLength={80}
        onChange={(event) => setTitle(event.target.value)}
        className="min-w-0 flex-1 basis-40 text-base"
      />
      <SeatsField
        id={`seats-${position.id}`}
        value={seats}
        onChange={(event) => setSeats(event.target.value)}
      />
      <Action
        tone="quiet"
        disabled={busy || !title.trim() || unchanged || !isSeatCount(winners)}
        onClick={() =>
          rename.mutate({
            positionId: position.id,
            title: title.trim(),
            seats: winners,
          })
        }
      >
        Save
      </Action>
      <ConfirmDialog
        title={`Remove ${position.title}?`}
        body={
          position.candidates.length > 0
            ? "Its nominations are removed too. This cannot be undone."
            : "This cannot be undone."
        }
        action="Remove position"
        danger
        onConfirm={() => remove.mutate({ positionId: position.id })}
      >
        <Action tone="danger" disabled={busy || last}>
          Remove
        </Action>
      </ConfirmDialog>
    </li>
  );
}

export function PositionsDialog({
  election,
  disabled,
}: {
  election: Election;
  disabled: boolean;
}) {
  const refresh = useRefresh();
  const [open, setOpen] = useState(false);
  const add = useMutation(ElectionService.method.addPosition, {
    onSuccess: async () => {
      toast.success("Position added.");
      await refresh();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Action tone="quiet" disabled={disabled}>
          Edit positions
        </Action>
      </DialogTrigger>
      <DialogContent
        // A stray click outside must not throw away a half-typed position.
        onInteractOutside={(outside) => outside.preventDefault()}
        className="max-h-[85dvh] overflow-y-auto"
      >
        <DialogHeader>
          <DialogTitle>Positions</DialogTitle>
          <DialogDescription>Locked once voting opens.</DialogDescription>
        </DialogHeader>
        <ul className="grid gap-3">
          {election.positions.map((position) => (
            <PositionRow
              key={`${position.id}-${position.title}-${position.seats}`}
              position={position}
              last={election.positions.length <= 1}
            />
          ))}
        </ul>
        <form
          className="flex flex-wrap items-end gap-2"
          onSubmit={(event) => {
            event.preventDefault();
            const form = event.currentTarget;
            const data = new FormData(form);
            const title = text(data.get("title")).trim();
            if (!title) return;
            add.mutate(
              {
                electionId: election.id,
                title,
                seats: Number(text(data.get("seats"))),
              },
              { onSuccess: () => form.reset() },
            );
          }}
        >
          <div className="grid min-w-0 flex-1 basis-40 gap-2">
            <Label htmlFor={`add-position-${election.id}`}>New position</Label>
            <Input
              id={`add-position-${election.id}`}
              name="title"
              maxLength={80}
              className="text-base"
            />
          </div>
          <SeatsField
            id={`add-seats-${election.id}`}
            name="seats"
            defaultValue={1}
          />
          <Action tone="primary" type="submit" disabled={add.isPending}>
            Add
          </Action>
        </form>
        <DialogFooter>
          <DialogClose asChild>
            <Action tone="quiet" type="button">
              Done
            </Action>
          </DialogClose>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function ExportTally({ election }: { election: Election }) {
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  return (
    <Action
      tone="quiet"
      disabled={busy}
      onClick={async () => {
        setBusy(true);
        try {
          // Every click is a fresh, logged export, never a cached one.
          const { rows, title, year } = await callUnaryMethod(
            transport,
            ElectionService.method.exportTally,
            { electionId: election.id },
          );
          const slug = `${title}-${year}`
            .toLowerCase()
            .replace(/[^a-z0-9]+/g, "-")
            .replace(/^-|-$/g, "");
          downloadCsv(`election-tally-${slug}.csv`, toCsv(tallyRows(rows)));
          toast.success("Tally exported.");
        } catch (error) {
          toast.error(errorText(error));
        } finally {
          setBusy(false);
        }
      }}
    >
      {busy ? "Exporting..." : "Export tally (CSV)"}
    </Action>
  );
}

export function Schedule({
  election,
  approvalOpens,
}: {
  election: Election;
  /** Voting is overdue and the next approval opens it. */
  approvalOpens: boolean;
}) {
  const { opensAt, closesAt, minCheckIns, rollSize } = election;
  const late = approvalOpens
    ? "Approving anyone opens voting now. To review everyone first, move the opening time."
    : election.stuck;
  return (
    <ul className="text-ink-muted text-body-sm mt-2 grid gap-0.5">
      <li>Voting opens: {opensAt ? formatDeadline(opensAt) : "by hand"}</li>
      <li>Voting closes: {closesAt ? formatDeadline(closesAt) : "by hand"}</li>
      {late && (
        <li className="text-destructive font-semibold" role="status">
          Voting should have opened already. {late}
        </li>
      )}
      <li>
        {rollSize === null
          ? `Voters: ${minCheckIns}+ check-in${minCheckIns === 1 ? "" : "s"} this school year, list frozen when voting opens`
          : `${rollSize} eligible voter${rollSize === 1 ? "" : "s"}, list frozen`}
      </li>
    </ul>
  );
}
