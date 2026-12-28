"use client";

import { CommitteeService } from "@buzz/contract/gen/buzz/v1/committee_pb";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { Fragment } from "react";
import { toast } from "sonner";

import { QueryError } from "~/app/portal/_components/query-error";
import { ChangedElsewhere } from "~/app/portal/_components/changed-elsewhere";
import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import { Action } from "~/app/portal/_components/controls";
import { pageTitle, panel } from "~/app/portal/_components/styles";
import { statusLabel } from "~/app/portal/_lib/committee-status";
import { formatDate } from "~/app/portal/_lib/format";
import { noticeToast } from "~/app/portal/_lib/notice";
import { useServerDraft } from "~/app/portal/_lib/use-server-draft";
import { useWarnBeforeLeaving } from "~/app/portal/_lib/use-warn-before-leaving";
import { Badge } from "~/components/ui/badge";
import { Label } from "~/components/ui/label";
import { Skeleton } from "~/components/ui/skeleton";
import { Textarea } from "~/components/ui/textarea";
import { interviewScript } from "~/data/committee-interviews";
import {
  committeeExpectations,
  committees,
  selectedCommitteeIds,
} from "~/data/committees";
import { cn } from "~/lib/utils";
import {
  committeeStatus,
  toApplicationRow,
  type ApplicationRow,
} from "~/rpc/committee";
import { toNotice } from "~/rpc/common";
import { errorText, isOutOfDate } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";

type Row = ApplicationRow;

const statuses = [
  "submitted",
  "interviewing",
  "accepted",
  "declined",
  "withdrawn",
] as const;

function Answer({ label, value }: { label: string; value: string | null }) {
  if (!value) return null;
  return (
    <div>
      <p className="text-body-sm text-navy-deep font-bold">{label}</p>
      <p className="text-navy-deep text-body mt-2 wrap-anywhere whitespace-pre-wrap">
        {value}
      </p>
    </div>
  );
}

export function CommitteeApplication({
  applicationId,
}: {
  applicationId: string;
}) {
  const invalidate = useInvalidate();
  const query = useQuery(
    CommitteeService.method.byId,
    { id: applicationId },
    { select: toApplicationRow },
  );
  const setStatus = useMutation(CommitteeService.method.setStatus, {
    onSuccess: async ({ notice }) => {
      const { kind, message } = noticeToast(toNotice(notice), {
        done: "Status updated.",
        unit: "email",
        audience: "the applicant",
        followUp: "Tell them the decision yourself.",
      });
      toast[kind](message);
      await invalidate(
        CommitteeService.method.byId,
        CommitteeService.method.list,
      );
    },
    onError: async (error) => {
      toast.error(errorText(error));
      // The member may have withdrawn, or another officer decided, since this
      // was read.
      await invalidate(
        CommitteeService.method.byId,
        CommitteeService.method.list,
      );
    },
  });
  if (query.isPending) {
    return (
      <div className="grid gap-3">
        <Skeleton className="h-7 w-64 max-w-full rounded lg:h-12" />
        <Skeleton className="h-24 w-full rounded" />
      </div>
    );
  }

  // Only before the first answer: a failed refetch must not drop typed notes.
  if (!query.data) {
    return <QueryError query={query} variant="card" />;
  }

  const row = query.data;
  return (
    <ApplicationBody
      key={row.id}
      row={row}
      statusPending={setStatus.isPending}
      onStatus={(status) =>
        setStatus.mutate({
          id: row.id,
          status: committeeStatus.value(status),
          expectedStatus: committeeStatus.value(row.status),
        })
      }
    />
  );
}

/** Notes as Go stores them: trimmed (parseNotes in rpc/committee). */
const stored = (notes: string) => notes.trim();

function ApplicationBody({
  row,
  statusPending,
  onStatus,
}: {
  row: Row;
  statusPending: boolean;
  onStatus: (status: Row["status"]) => void;
}) {
  const invalidate = useInvalidate();
  const saveNotes = useMutation(CommitteeService.method.setNotes, {
    onSuccess: async (saved, { officerNotes }) => {
      markSaved(officerNotes ?? "", saved.officerNotes);
      toast.success("Notes saved.");
      await invalidate(CommitteeService.method.byId);
    },
    onError: async (error) => {
      toast.error(errorText(error));
      // Someone else's notes, for the notice, or these when only the answer
      // was lost.
      if (isOutOfDate(error)) {
        await invalidate(CommitteeService.method.byId);
      }
    },
  });
  const savedNotes = row.officerNotes ?? "";
  const {
    draft: notes,
    dirty,
    setDraft: setNotes,
    changed,
    revision,
    markSent,
    markSaved,
    load,
  } = useServerDraft(savedNotes, saveNotes.isPending, stored, savedNotes);
  useWarnBeforeLeaving(dirty);
  const picked = selectedCommitteeIds(row);
  const script = interviewScript(picked);

  return (
    <div className="grid gap-10 xl:grid-cols-[minmax(0,1fr)_20rem] xl:items-start">
      <div>
        <div className="flex flex-wrap items-start justify-between gap-4">
          <div className="min-w-0">
            <h1 className={pageTitle}>{row.name ?? row.email}</h1>
            <p className="text-ink-muted text-body-sm mt-2 wrap-anywhere">
              {row.email}
            </p>
            <p className="text-ink-muted text-body-sm mt-1 wrap-anywhere">
              {row.discordHandle}
            </p>
            <p className="text-ink-muted text-body-sm mt-1">
              Submitted {formatDate(row.submittedAt)}
            </p>
          </div>
          <Badge
            variant={
              row.status === "accepted"
                ? "default"
                : row.status === "declined"
                  ? "destructive"
                  : "secondary"
            }
            className="font-semibold"
          >
            {statusLabel[row.status]}
          </Badge>
        </div>

        <p className="text-navy-deep mt-6 font-semibold">
          {picked
            .map(
              (id) =>
                committees.find((committee) => committee.id === id)?.title ??
                id,
            )
            .join(" · ")}
        </p>

        <div className="mt-10 grid gap-8">
          <Answer
            label="Why Events, and what would you run?"
            value={row.eventsWhy}
          />
          <Answer label="Clubs to collaborate with" value={row.eventsCollabs} />
          <Answer label="Why Marketing?" value={row.marketingWhy} />
          <Answer
            label="Where they can advertise SASE"
            value={row.marketingConnections}
          />
          <Answer label="Why Treasury?" value={row.treasuryWhy} />
          <Answer label="Why the website team?" value={row.websiteWhy} />
          <Answer label="Things they have built" value={row.websiteLinks} />
          <Answer label="Other orgs this year" value={row.otherOrgs} />
          <Answer label="Anything else" value={row.comments} />
        </div>
      </div>

      <aside className={cn(panel, "grid gap-8 p-4")}>
        <div>
          <p className="text-body-sm text-navy-deep font-bold">Status</p>
          {row.status === "withdrawn" ? (
            <p className="text-ink-muted text-body-sm mt-3">
              This application was withdrawn.
            </p>
          ) : (
            <div className="mt-3 flex flex-wrap gap-2">
              {statuses.map((status) => {
                const decision = status === "accepted" || status === "declined";
                // Withdrawn is one way: nothing here moves it on.
                const asks = decision || status === "withdrawn";
                const button = (
                  <Action
                    tone={status === row.status ? "primary" : "quiet"}
                    disabled={statusPending || status === row.status}
                    className={
                      status === row.status ? "disabled:opacity-100" : undefined
                    }
                    onClick={asks ? undefined : () => onStatus(status)}
                  >
                    {statusLabel[status]}
                  </Action>
                );
                // A decision may email the applicant, which cannot be recalled, so
                // it asks first too.
                return asks ? (
                  <ConfirmDialog
                    key={status}
                    title={`Mark this application ${statusLabel[status].toLowerCase()}?`}
                    body={
                      decision
                        ? `Tell ${row.name ?? row.email} the decision yourself too.`
                        : "You cannot change the status afterwards. They can apply again while applications are open."
                    }
                    action={`Mark ${statusLabel[status].toLowerCase()}`}
                    danger={status === "declined"}
                    onConfirm={() => onStatus(status)}
                  >
                    {button}
                  </ConfirmDialog>
                ) : (
                  <Fragment key={status}>{button}</Fragment>
                );
              })}
            </div>
          )}
        </div>

        <form
          className="grid gap-3"
          onSubmit={(event) => {
            event.preventDefault();
            markSent(notes);
            saveNotes.mutate({
              id: row.id,
              officerNotes: notes,
              expectedNotes: revision,
            });
          }}
        >
          <Label htmlFor="officer-notes">Interview notes</Label>
          <p id="officer-notes-privacy" className="text-ink-muted text-sm">
            Members never see your notes.
          </p>
          {changed && (
            <ChangedElsewhere what="these notes" refused onLoad={load} />
          )}
          <Textarea
            id="officer-notes"
            aria-describedby="officer-notes-privacy"
            value={notes}
            onChange={(event) => setNotes(event.target.value)}
            maxLength={4000}
            rows={8}
            className="bg-white text-base"
          />
          <Action type="submit" tone="primary" disabled={saveNotes.isPending}>
            {saveNotes.isPending ? "Saving..." : "Save notes"}
          </Action>
        </form>

        <div>
          <p className="text-body-sm text-navy-deep font-bold">
            Shared expectations
          </p>
          <ul className="text-ink-muted text-body-sm mt-3 grid gap-2">
            {committeeExpectations.map((item) => (
              <li key={item}>{item}</li>
            ))}
          </ul>
        </div>

        {script.map((block) => (
          <div key={block.id}>
            <p className="text-body-sm text-navy-deep font-bold">
              {block.title} interview
            </p>
            <p className="text-ink-muted text-body-sm mt-3 font-semibold">
              Role
            </p>
            <ul className="text-ink-muted text-body-sm mt-2 grid gap-1">
              {block.responsibilities.map((item) => (
                <li key={item}>{item}</li>
              ))}
            </ul>
            <p className="text-ink-muted text-body-sm mt-4 font-semibold">
              Questions
            </p>
            <ol className="text-navy-deep text-body-sm mt-2 grid list-decimal gap-2 pl-5">
              {block.questions.map((question) => (
                <li key={question.id}>{question.prompt}</li>
              ))}
            </ol>
          </div>
        ))}
      </aside>
    </div>
  );
}
