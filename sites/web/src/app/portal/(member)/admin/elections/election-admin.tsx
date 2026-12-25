"use client";

import { ElectionService } from "@buzz/contract/gen/buzz/v1/election_pb";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import Link from "next/link";
import { useState } from "react";
import { toast } from "sonner";

import { QueryError } from "~/app/portal/_components/query-error";
import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import { Action } from "~/app/portal/_components/controls";
import { noticeToast } from "~/app/portal/_lib/notice";
import { Badge } from "~/components/ui/badge";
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
import {
  adminElections,
  electionYears,
  outcomeLabel,
  phaseEnum,
  statusEnum,
  type AdminElection,
} from "~/rpc/elections";
import { toNotice } from "~/rpc/common";
import { dropCache } from "~/rpc/drop-cache";
import { errorText } from "~/rpc/errors";
import { timestampOrUnset } from "~/rpc/events";
import {
  ExportTally,
  PositionsDialog,
  readSchedule,
  Schedule,
  ScheduleDialog,
  ScheduleFields,
  text,
  useRefresh,
} from "./election-controls";
import { BoardPhotos } from "./board-photos";
import { revalidateBoard } from "./revalidate-board";

type Election = AdminElection;

type Phase = Election["phase"];

const phaseLabel: Record<Phase, string> = {
  nominating: "Nominations open",
  voting: "Voting open",
  closed: "Voting closed",
  published: "Results published",
};

const advance: Partial<
  Record<Phase, { to: Phase; label: string; body: string }>
> = {
  nominating: {
    to: "voting",
    label: "Open voting",
    body: "Only approved candidates go on the ballot, and the ballot is locked once voting opens. Members who checked in this school year are emailed.",
  },
  voting: {
    to: "closed",
    label: "Close voting",
    body: "No more ballots are accepted. You will see the counts; members will not until you publish.",
  },
  closed: {
    to: "published",
    label: "Publish results",
    body: "Every member will see the counts for each position. Members who checked in this school year are emailed.",
  },
};

/** Voters hear about an election by email; a failed send is the officer's to follow up. */
const electionNotice = (done: string) => ({
  done,
  unit: "email",
  audience: "eligible members",
  followUp: "Post it in Discord too.",
});

function CreateElection() {
  const refresh = useRefresh();
  const [open, setOpen] = useState(false);
  const create = useMutation(ElectionService.method.create, {
    onSuccess: async ({ notice }) => {
      const { kind, message } = noticeToast(
        toNotice(notice),
        electionNotice("Election created. Nominations are open."),
      );
      toast[kind](message);
      setOpen(false);
      await refresh();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Action tone="primary">New election</Action>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>New election</DialogTitle>
          <DialogDescription>
            Nominations open as soon as you create it, and members who checked
            in this school year are emailed.
          </DialogDescription>
        </DialogHeader>
        <form
          className="grid gap-5"
          onSubmit={(event) => {
            event.preventDefault();
            const data = new FormData(event.currentTarget);
            const title = text(data.get("title")).trim();
            const positions = text(data.get("positions"))
              .split("\n")
              .map((line) => line.trim())
              .filter(Boolean);
            const schedule = readSchedule(data);
            create.mutate({
              title,
              positions,
              opensAt: timestampOrUnset(schedule.opensAt),
              closesAt: timestampOrUnset(schedule.closesAt),
              minCheckIns: schedule.minCheckIns,
            });
          }}
        >
          <div className="grid gap-2">
            <Label htmlFor="election-title">Title</Label>
            <Input
              id="election-title"
              name="title"
              required
              maxLength={120}
              defaultValue="Executive board election"
              className="text-base"
            />
          </div>
          <div className="grid gap-2">
            <Label htmlFor="election-positions">Positions, one per line</Label>
            <Textarea
              id="election-positions"
              name="positions"
              required
              rows={6}
              placeholder={"President\nVice President\nTreasurer\nSecretary"}
              aria-describedby="election-positions-hint"
              className="text-base"
            />
            <p
              id="election-positions-hint"
              className="text-ink-muted text-body-sm"
            >
              List each position once. If more than one person wins it, set how
              many under Edit positions.
            </p>
          </div>
          <ScheduleFields idPrefix="new-election" />
          <DialogFooter className="gap-2 sm:gap-2">
            <DialogClose asChild>
              <Action tone="quiet" type="button">
                Cancel
              </Action>
            </DialogClose>
            <Action tone="primary" type="submit" disabled={create.isPending}>
              {create.isPending ? "Creating..." : "Create election"}
            </Action>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function Confirm({
  trigger,
  title,
  body,
  action,
  onConfirm,
  disabled,
  danger,
}: {
  trigger: string;
  title: string;
  body: React.ReactNode;
  action: string;
  onConfirm: () => void;
  disabled: boolean;
  danger?: boolean;
}) {
  return (
    <ConfirmDialog
      title={title}
      body={body}
      action={action}
      danger={danger}
      onConfirm={onConfirm}
    >
      <Action tone={danger ? "danger" : "quiet"} disabled={disabled}>
        {trigger}
      </Action>
    </ConfirmDialog>
  );
}

/** To check before voting opens, after which the number of winners is locked. */
function WinnersToCheck({ positions }: { positions: Election["positions"] }) {
  const several = positions.filter((position) => position.seats > 1);
  if (several.length === 0) {
    return <span className="mt-2 block">Every position has one winner.</span>;
  }
  return several.map((position) => (
    <span key={position.id} className="mt-2 block font-bold">
      {position.title}: {position.seats} winners
    </span>
  ));
}

function ElectionPanel({
  election,
  readOnly,
}: {
  election: Election;
  readOnly: boolean;
}) {
  const refresh = useRefresh();
  const onError = (error: unknown) => toast.error(errorText(error));
  const setPhase = useMutation(ElectionService.method.setPhase, {
    onSuccess: async ({ notice, phase }) => {
      const { kind, message } = noticeToast(
        toNotice(notice),
        electionNotice("Election updated."),
      );
      toast[kind](message);
      await refresh();
      // Published results decide who the public board lists. Go has already
      // moved the phase, so a failed cache drop only delays the board.
      if (phase === phaseEnum("published")) {
        await dropCache(
          revalidateBoard,
          "Results published. The public board may take a moment to update.",
        );
      }
    },
    onError,
  });
  const review = useMutation(ElectionService.method.setCandidateStatus, {
    onSuccess: async (_, variables) => {
      const approved = variables.status === statusEnum("approved");
      toast.success(
        approved
          ? "Candidate approved. They are on the ballot."
          : "Candidate rejected. They are off the ballot.",
      );
      await refresh();
    },
    onError,
  });
  const remove = useMutation(ElectionService.method.delete, {
    onSuccess: async () => {
      toast.success("Election deleted.");
      await refresh();
    },
    onError,
  });

  const busy = setPhase.isPending || review.isPending || remove.isPending;
  const next = advance[election.phase];
  const showCounts =
    election.phase === "closed" || election.phase === "published";

  return (
    <li className="border-navy-deep rounded-[1.125rem] border-2 bg-white p-5 sm:p-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="text-navy-deep text-lg font-extrabold">
            {election.title}
          </h2>
          <p className="text-ink-muted text-body-sm">{election.year}</p>
          <Schedule election={election} />
        </div>
        <Badge variant="secondary">{phaseLabel[election.phase]}</Badge>
      </div>

      <div className="mt-5 grid gap-6">
        {election.positions.map((position) => {
          const unit = position.seats > 1 ? "points" : "votes";
          return (
            <div key={position.id}>
              <div className="flex flex-wrap items-baseline justify-between gap-2">
                <h3 className="text-navy-deep font-semibold">
                  {position.title}
                  {position.seats > 1 && (
                    <span className="text-ink-muted text-body-sm font-normal">
                      {" "}
                      ({position.seats} win)
                    </span>
                  )}
                </h3>
                {election.phase !== "nominating" && (
                  <p className="text-ink-muted text-body-sm tabular-nums">
                    {position.voters}{" "}
                    {position.voters === 1 ? "ballot" : "ballots"}
                  </p>
                )}
              </div>
              {position.candidates.length === 0 ? (
                <p className="text-ink-muted text-body-sm mt-2">
                  No nominations yet.
                </p>
              ) : (
                <ul className="border-navy-deep divide-navy-deep mt-2 divide-y-2 rounded-[1.125rem] border-2">
                  {position.candidates.map((candidate) => (
                    <li key={candidate.id} className="px-4 py-3">
                      <div className="flex flex-wrap items-start justify-between gap-2">
                        <div className="min-w-0">
                          <p className="text-navy-deep font-semibold">
                            {candidate.name ?? candidate.email}
                            {candidate.outcome && (
                              <Badge className="bg-gold-bright text-navy-deep ml-2 border-transparent whitespace-normal">
                                {outcomeLabel(
                                  candidate.outcome,
                                  "Leading",
                                  position.seats,
                                )}
                              </Badge>
                            )}
                          </p>
                          <p className="text-ink-muted text-body-sm break-all">
                            {candidate.email}
                          </p>
                        </div>
                        {showCounts ? (
                          <span className="text-navy-deep font-bold tabular-nums">
                            {candidate.votes} {unit}
                          </span>
                        ) : (
                          <Badge variant="secondary" className="capitalize">
                            {candidate.status}
                          </Badge>
                        )}
                      </div>
                      <p className="text-ink-muted text-body-sm mt-2 italic">
                        {candidate.statement}
                      </p>
                      {!readOnly && election.phase === "nominating" && (
                        <div className="mt-2 flex flex-wrap gap-2">
                          {candidate.status !== "approved" && (
                            <Action
                              tone="primary"
                              disabled={busy}
                              aria-label={`Approve ${candidate.name ?? candidate.email} for ${position.title}`}
                              onClick={() =>
                                review.mutate({
                                  candidateId: candidate.id,
                                  status: statusEnum("approved"),
                                })
                              }
                            >
                              Approve
                            </Action>
                          )}
                          {candidate.status !== "rejected" && (
                            <Action
                              tone="quiet"
                              disabled={busy}
                              aria-label={`Reject ${candidate.name ?? candidate.email} for ${position.title}`}
                              onClick={() =>
                                review.mutate({
                                  candidateId: candidate.id,
                                  status: statusEnum("rejected"),
                                })
                              }
                            >
                              Reject
                            </Action>
                          )}
                        </div>
                      )}
                    </li>
                  ))}
                </ul>
              )}
            </div>
          );
        })}
      </div>

      {showCounts && (
        <div className="border-navy-deep mt-5 flex flex-wrap gap-2 border-t-2 pt-4">
          <ExportTally election={election} />
        </div>
      )}

      {!readOnly && (next ?? election.phase === "voting") && (
        <div className="border-navy-deep mt-5 flex flex-wrap gap-2 border-t-2 pt-4">
          {(election.phase === "nominating" || election.phase === "voting") && (
            <ScheduleDialog election={election} disabled={busy} />
          )}
          {election.phase === "nominating" && (
            <PositionsDialog election={election} disabled={busy} />
          )}
          {next && (
            <Confirm
              trigger={next.label}
              title={`${next.label}?`}
              body={
                <>
                  {next.body}
                  {next.to === "voting" && (
                    <WinnersToCheck positions={election.positions} />
                  )}
                </>
              }
              action={next.label}
              disabled={busy}
              onConfirm={() =>
                setPhase.mutate({
                  electionId: election.id,
                  phase: phaseEnum(next.to),
                })
              }
            />
          )}
          {election.phase === "voting" && (
            <Confirm
              trigger="Back to nominations"
              title="Reopen nominations?"
              body="Only possible while nobody has voted. The ballot unlocks for edits."
              action="Reopen nominations"
              disabled={busy}
              onConfirm={() =>
                setPhase.mutate({
                  electionId: election.id,
                  phase: phaseEnum("nominating"),
                })
              }
            />
          )}
          {election.phase === "nominating" && (
            <Confirm
              danger
              trigger="Delete"
              title={`Delete ${election.title}?`}
              body="Positions and nominations are removed. This cannot be undone."
              action="Delete election"
              disabled={busy}
              onConfirm={() => remove.mutate({ electionId: election.id })}
            />
          )}
        </div>
      )}
    </li>
  );
}

export function ElectionAdmin({
  currentYear,
  superAdmin = false,
}: {
  currentYear: string;
  superAdmin?: boolean;
}) {
  const [picked, setYear] = useState<string | null>(null);
  const year = picked ?? currentYear;
  const years = useQuery(
    ElectionService.method.years,
    {},
    { select: electionYears },
  );
  const list = useQuery(
    ElectionService.method.list,
    { year },
    { select: adminElections },
  );
  const readOnly = year !== currentYear;

  return (
    <>
      <div className="mb-8 flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-3">
          <Label htmlFor="election-year">School year</Label>
          <Select value={year} onValueChange={setYear}>
            <SelectTrigger id="election-year" className="h-auto min-h-11 w-40">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {(years.data ?? [currentYear]).map((option) => (
                <SelectItem key={option} value={option}>
                  {option}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          {readOnly && (
            <p className="text-ink-muted text-body-sm">Past year, read only.</p>
          )}
        </div>
        {!readOnly && <CreateElection />}
      </div>

      {!readOnly &&
        list.data?.some((election) => election.phase === "published") && (
          <p className="text-navy-deep text-body mb-5">
            Winning a seat does not give officer access.{" "}
            {superAdmin ? (
              <Link
                href="/portal/admin/handover"
                className="font-bold underline underline-offset-4"
              >
                Run the officer handover.
              </Link>
            ) : (
              "Ask a super admin to run the officer handover."
            )}
          </p>
        )}

      {list.isPending ? (
        <Skeleton className="h-40 w-full rounded-[1.125rem]" />
      ) : list.error ? (
        <QueryError query={list} />
      ) : list.data.length === 0 ? (
        <p className="text-ink-muted text-body">
          {readOnly
            ? `No elections in ${year}.`
            : "No election this school year yet. Create one to open nominations."}
        </p>
      ) : (
        <ul className="grid gap-5">
          {list.data.map((election) => (
            <ElectionPanel
              key={election.id}
              election={election}
              readOnly={readOnly}
            />
          ))}
        </ul>
      )}
      {!readOnly && <BoardPhotos />}
    </>
  );
}
