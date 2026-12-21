"use client";

import { ElectionService } from "@buzz/contract/gen/buzz/v1/election_pb";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useState } from "react";
import { toast } from "sonner";

import { QueryError } from "~/app/portal/_components/query-error";
import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import { Badge } from "~/components/ui/badge";
import { SoftButton } from "~/app/portal/_components/controls";
import { Button } from "~/components/ui/button";
import { Label } from "~/components/ui/label";
import { Skeleton } from "~/components/ui/skeleton";
import { Textarea } from "~/components/ui/textarea";
import { CHAPTER_ZONE } from "~/lib/event-time";
import { currentElections, type CurrentElections } from "~/rpc/elections";
import { errorText } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";

type Election = CurrentElections["elections"][number];
type Position = Election["positions"][number];

const phaseLabel = {
  nominating: "Taking nominations",
  voting: "Voting open",
  closed: "Counting votes",
  published: "Results",
} as const;

const candidacyLabel = {
  pending: "Waiting for officer review",
  approved: "On the ballot",
  rejected: "Not approved",
} as const;

function useRefresh() {
  const invalidate = useInvalidate();
  return () => invalidate(ElectionService.method.current);
}

function RunForPosition({ position }: { position: Position }) {
  const refresh = useRefresh();
  const [open, setOpen] = useState(false);
  const [statement, setStatement] = useState("");
  const nominate = useMutation(ElectionService.method.nominate, {
    onSuccess: async () => {
      toast.success("Nomination sent to the officers.");
      setOpen(false);
      setStatement("");
      await refresh();
    },
    onError: (error) => toast.error(errorText(error)),
  });
  const withdraw = useMutation(ElectionService.method.withdrawNomination, {
    onSuccess: async () => {
      toast.success("Nomination withdrawn.");
      await refresh();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  if (position.mine) {
    return (
      <div className="mt-3">
        <Badge variant="secondary">
          {candidacyLabel[position.mine.status]}
        </Badge>
        <p className="text-ink-muted text-body-sm mt-2 italic">
          {position.mine.statement}
        </p>
        <ConfirmDialog
          title={`Withdraw from ${position.title}?`}
          body="Your nomination and statement come off the ballot. You can run again while nominations are open."
          action="Withdraw"
          danger
          onConfirm={() => withdraw.mutate({ candidateId: position.mine!.id })}
        >
          <SoftButton
            type="button"
            variant="ghost"
            disabled={withdraw.isPending}
            className="text-ink-muted mt-1 h-11 px-0"
          >
            {withdraw.isPending ? "Withdrawing..." : "Withdraw my nomination"}
          </SoftButton>
        </ConfirmDialog>
      </div>
    );
  }

  if (!open) {
    return (
      <Button
        type="button"
        variant="outline"
        onClick={() => setOpen(true)}
        className="mt-3 min-h-11"
      >
        Run for {position.title}
      </Button>
    );
  }

  const fieldId = `statement-${position.id}`;
  return (
    <form
      className="mt-3 grid gap-3"
      onSubmit={(event) => {
        event.preventDefault();
        nominate.mutate({ positionId: position.id, statement });
      }}
    >
      <Label htmlFor={fieldId}>Why you, in a few sentences</Label>
      <Textarea
        id={fieldId}
        required
        maxLength={1000}
        rows={4}
        value={statement}
        onChange={(event) => setStatement(event.target.value)}
        className="text-base"
      />
      <div className="flex gap-2">
        <SoftButton
          type="submit"
          disabled={nominate.isPending}
          className="bg-navy hover:bg-navy-deep min-h-11 text-white"
        >
          {nominate.isPending ? "Sending..." : "Submit nomination"}
        </SoftButton>
        <Button
          type="button"
          variant="ghost"
          onClick={() => setOpen(false)}
          className="min-h-11"
        >
          Cancel
        </Button>
      </div>
    </form>
  );
}

function Ballot({
  position,
  eligible,
}: {
  position: Position;
  eligible: boolean;
}) {
  const refresh = useRefresh();
  const [choice, setChoice] = useState<string | null>(null);
  const vote = useMutation(ElectionService.method.vote, {
    onSuccess: async () => {
      toast.success("Vote recorded.");
      await refresh();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  if (position.candidates.length === 0) {
    return (
      <p className="text-ink-muted text-body-sm mt-3">
        Nobody is on the ballot for this position.
      </p>
    );
  }

  const voted = position.voted;
  const chosen = position.candidates.find(
    (candidate) => candidate.id === choice,
  );
  return (
    <form
      className="mt-3 grid gap-3"
      onSubmit={(event) => event.preventDefault()}
    >
      <fieldset className="grid gap-3" disabled={!!voted || !eligible}>
        <legend className="sr-only">Vote for {position.title}</legend>
        {position.candidates.map((candidate) => (
          <label
            key={candidate.id}
            className="border-hairline has-[:checked]:border-navy has-[:checked]:bg-cream flex cursor-pointer gap-3 rounded-lg border p-4 has-[:disabled]:cursor-default"
          >
            <input
              type="radio"
              name={`vote-${position.id}`}
              value={candidate.id}
              checked={!voted && choice === candidate.id}
              onChange={() => setChoice(candidate.id)}
              className="accent-navy mt-1 size-4 shrink-0"
            />
            <span>
              <span className="text-navy block font-semibold">
                {candidate.name}
              </span>
              <span className="text-ink-muted text-body-sm mt-1 block">
                {candidate.statement}
              </span>
            </span>
          </label>
        ))}
      </fieldset>
      {voted ? (
        <p className="text-ink-muted text-body-sm">
          Your vote is recorded. Ballots are final and secret: nobody, you
          included, can look up which candidate you chose.
        </p>
      ) : (
        eligible && (
          <>
            {!choice && (
              <p
                id={`vote-hint-${position.id}`}
                className="text-ink-muted text-body-sm"
              >
                Choose a candidate to cast your vote.
              </p>
            )}
            <ConfirmDialog
              title={`Vote for ${chosen?.name ?? "this candidate"}?`}
              body={`This is your ${position.title} vote. Ballots are final and secret, so it cannot be changed.`}
              action="Cast vote"
              onConfirm={() => {
                if (choice)
                  vote.mutate({
                    positionId: position.id,
                    candidateId: choice,
                  });
              }}
            >
              <SoftButton
                type="button"
                disabled={!choice || vote.isPending}
                aria-describedby={
                  !choice ? `vote-hint-${position.id}` : undefined
                }
                className="bg-navy hover:bg-navy-deep min-h-11 w-full text-white sm:w-auto"
              >
                {vote.isPending
                  ? "Voting..."
                  : `Cast vote for ${position.title}`}
              </SoftButton>
            </ConfirmDialog>
          </>
        )
      )}
    </form>
  );
}

function Results({ position }: { position: Position }) {
  if (position.candidates.length === 0) {
    return (
      <p className="text-ink-muted text-body-sm mt-3">
        Nobody ran for this position.
      </p>
    );
  }

  const sorted = [...position.candidates].sort(
    (a, b) => (b.votes ?? 0) - (a.votes ?? 0),
  );
  const top = sorted[0]?.votes ?? 0;
  const leaders = sorted.filter((candidate) => (candidate.votes ?? 0) === top);
  const tie = top > 0 && leaders.length > 1;

  return (
    <ol className="border-hairline divide-hairline mt-3 divide-y rounded-xl border">
      {sorted.map((candidate) => {
        const won = top > 0 && (candidate.votes ?? 0) === top;
        return (
          <li
            key={candidate.id}
            className="flex items-center justify-between gap-3 px-4 py-3"
          >
            <span className="text-navy min-w-0 font-semibold">
              {candidate.name}
              {won && (
                <Badge className="bg-gold-bright text-navy ml-2 border-transparent">
                  {tie ? "Tied" : "Elected"}
                </Badge>
              )}
            </span>
            <span className="text-navy shrink-0 font-bold tabular-nums">
              {candidate.votes ?? 0}
            </span>
          </li>
        );
      })}
    </ol>
  );
}

const when = new Intl.DateTimeFormat("en-US", {
  weekday: "short",
  month: "short",
  day: "numeric",
  hour: "numeric",
  minute: "2-digit",
  timeZoneName: "short",
  timeZone: CHAPTER_ZONE,
});

const needed = (n: number) =>
  `at least ${n} event check-in${n === 1 ? "" : "s"}`;

function Schedule({ election }: { election: Election }) {
  const { phase, opensAt, closesAt } = election;
  if (phase === "nominating" && opensAt) {
    return (
      <p className="text-ink-muted text-body-sm mt-3">
        Voting opens {when.format(opensAt)}
        {closesAt && ` and closes ${when.format(closesAt)}`}.
      </p>
    );
  }
  if (phase === "voting" && closesAt) {
    return (
      <p className="text-ink-muted text-body-sm mt-3">
        Voting closes {when.format(closesAt)}.
      </p>
    );
  }
  return null;
}

function ElectionCard({
  election,
  checkIns,
}: {
  election: Election;
  checkIns: number;
}) {
  const { eligible } = election;
  return (
    <section className="border-hairline bg-paper/80 mt-8 rounded-xl border p-5 shadow-xs sm:p-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <h2 className="font-display text-navy text-h3 font-bold tracking-tight">
          {election.title}
        </h2>
        <Badge variant="secondary">{phaseLabel[election.phase]}</Badge>
      </div>

      <Schedule election={election} />
      {election.phase === "voting" && !eligible && (
        <p className="text-ink-muted text-body-sm mt-3">
          {election.rollFrozen
            ? "The voter list was frozen when voting opened, and you were not on it."
            : `Voting needs ${needed(election.minCheckIns)} this school year.`}{" "}
          Check-ins after voting opens do not change the list.
        </p>
      )}
      {election.phase === "nominating" && (
        <p className="text-ink-muted text-body-sm mt-3">
          {eligible
            ? `You have ${needed(election.minCheckIns)}, so you will be on the voter list when voting opens.`
            : `Voting will need ${needed(election.minCheckIns)} this school year, counted when voting opens. You have ${checkIns}.`}
        </p>
      )}
      {election.phase === "closed" && (
        <p className="text-ink-muted text-body-sm mt-3">
          Voting is closed. Officers are counting, and results will show here
          once published.
        </p>
      )}

      {election.phase !== "closed" && (
        <div className="mt-4 grid gap-6">
          {election.positions.map((position) => (
            <div key={position.id}>
              <h3 className="text-navy font-semibold">{position.title}</h3>
              {election.phase === "nominating" && (
                <>
                  {position.candidates.length > 0 && (
                    <p className="text-ink-muted text-body-sm mt-1">
                      Running:{" "}
                      {position.candidates.map((c) => c.name).join(", ")}
                    </p>
                  )}
                  <RunForPosition position={position} />
                </>
              )}
              {election.phase === "voting" && (
                <Ballot position={position} eligible={eligible} />
              )}
              {election.phase === "published" && (
                <Results position={position} />
              )}
            </div>
          ))}
        </div>
      )}
    </section>
  );
}

export function ElectionsView() {
  const current = useQuery(
    ElectionService.method.current,
    {},
    { select: currentElections },
  );

  if (current.isPending) {
    return (
      <div
        aria-busy="true"
        aria-live="polite"
        className="mx-auto w-full max-w-2xl px-5 py-10 sm:px-6 sm:py-14"
      >
        <span className="sr-only">Loading elections.</span>
        <Skeleton className="h-10 w-64 rounded-lg" />
        <Skeleton className="mt-8 h-48 w-full rounded-xl" />
      </div>
    );
  }
  if (current.error) {
    return (
      <QueryError query={current} className="mx-auto max-w-2xl px-5 py-10" />
    );
  }

  const { year, checkIns, elections } = current.data;
  return (
    <div className="mx-auto w-full max-w-2xl px-5 py-10 sm:px-6 sm:py-14">
      <p className="text-eyebrow tracking-caps text-gold-ink font-semibold uppercase">
        Elections · {year}
      </p>
      <h1 className="font-display text-navy text-h2 mt-3 font-bold tracking-tight">
        Elect next year&apos;s board.
      </h1>
      <p className="text-ink-muted text-body mt-4">
        Run for a position with a short statement; officers approve the ballot.
        Members with enough event check-ins this school year can vote, once per
        position. Ballots are secret.
      </p>

      {elections.length === 0 ? (
        <div className="border-hairline bg-cream mt-8 rounded-lg border border-dashed px-6 py-10 text-center">
          <p className="font-display text-navy text-h3 font-bold">
            No election yet.
          </p>
          <p className="text-ink-muted text-body-sm mt-2">
            Nominations open here when the board starts one.
          </p>
        </div>
      ) : (
        elections.map((election) => (
          <ElectionCard
            key={election.id}
            election={election}
            checkIns={checkIns}
          />
        ))
      )}
    </div>
  );
}
