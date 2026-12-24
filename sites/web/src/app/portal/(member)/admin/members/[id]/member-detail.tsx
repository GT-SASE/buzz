"use client";

import { useMutation, useQuery } from "@connectrpc/connect-query";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useState } from "react";
import { toast } from "sonner";

import { AuditService } from "@buzz/contract/gen/buzz/v1/audit_pb";
import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";

import { QueryError } from "~/app/portal/_components/query-error";
import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import { EmptyState } from "~/app/portal/_components/portal-ui";
import {
  RemovalTerms,
  RemoveAccountForm,
} from "~/app/portal/_components/remove-account-form";
import { RoleBadge } from "~/app/portal/_components/role-badge";
import { RolePicker } from "~/app/portal/_components/role-picker";
import { formatDate, formatMonth } from "~/app/portal/_lib/format";
import { kicker, pageTitle, panel } from "~/app/portal/_components/styles";
import { InitialDisc } from "~/components/site";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import { Skeleton } from "~/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";
import { tierFor } from "~/data/portal";
import { cn } from "~/lib/utils";
import { dropCache } from "~/rpc/drop-cache";
import { errorText, isNotFound } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";
import { graduationYears, memberDetail, type HistoryRow } from "~/rpc/shapes-a";
import { revalidateBoard } from "../../elections/revalidate-board";

const columnHeading = "h-auto py-3";

function Figure({
  label,
  value,
  className,
}: {
  label: string;
  value: string;
  className?: string;
}) {
  return (
    <div className={cn(panel, "flex flex-col p-4 sm:p-5", className)}>
      <dt className="text-navy-deep text-body-sm font-bold">{label}</dt>
      <dd className="font-poster text-navy-deep mt-3 text-4xl leading-none tabular-nums sm:text-5xl">
        {value}
      </dd>
    </div>
  );
}

function HistoryTable({ children }: { children: React.ReactNode }) {
  return (
    <Table label="Check-in history" className="min-w-[34rem] text-left">
      <TableCaption className="sr-only">Check-in history</TableCaption>
      <TableHeader>
        <TableRow>
          <TableHead className={cn(columnHeading, "w-full pr-6")}>
            Event
          </TableHead>
          <TableHead className={cn(columnHeading, "pr-6")}>Date</TableHead>
          <TableHead className={cn(columnHeading, "pr-6 text-right")}>
            Points
          </TableHead>
          <TableHead className={columnHeading}>How</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>{children}</TableBody>
    </Table>
  );
}

function HistoryRows({ rows }: { rows: HistoryRow[] }) {
  return (
    <>
      {rows.map((row) => (
        <TableRow key={row.eventId} className="align-top">
          <TableCell className="py-2 pr-6 whitespace-normal">
            <Link
              href={`/portal/admin/events/${row.eventId}`}
              className="text-navy-deep inline-flex min-h-11 items-center font-semibold hover:underline"
            >
              {row.title}
            </Link>
            {row.location && (
              <p className="text-ink-muted text-body-sm">{row.location}</p>
            )}
          </TableCell>
          <TableCell className="text-ink-muted text-body-sm py-4 pr-6 tabular-nums">
            {formatDate(row.startsAt)}
            {/* The list is ordered by check-in, not by event date, so a manual
                grant lands out of order against the column above it. This is
                also the only record of when that grant happened. */}
            {formatDate(row.checkedInAt) !== formatDate(row.startsAt) && (
              <span className="text-ink-muted block">
                Checked in {formatDate(row.checkedInAt)}
              </span>
            )}
          </TableCell>
          <TableCell className="text-gold-ink py-4 pr-6 text-right font-semibold tabular-nums">
            +{row.pointsEarned}
          </TableCell>
          <TableCell className="text-ink-muted text-body-sm py-4">
            {row.method === "manual" ? "Added by an officer" : "Scanned"}
          </TableCell>
        </TableRow>
      ))}
    </>
  );
}

function HistoryCards({ rows }: { rows: HistoryRow[] }) {
  return (
    <ul className="grid gap-3 md:hidden">
      {rows.map((row) => (
        <li key={row.eventId}>
          <Link
            href={`/portal/admin/events/${row.eventId}`}
            className="border-navy-deep hover:bg-dino-pale active:bg-dino-pale block min-h-11 rounded-[1.125rem] border-2 px-4 py-4"
          >
            <p className="text-navy-deep font-semibold">{row.title}</p>
            {row.location && (
              <p className="text-ink-muted text-body-sm mt-1">{row.location}</p>
            )}
            <p className="text-ink-muted text-body-sm mt-2 tabular-nums">
              {formatDate(row.startsAt)}
              {formatDate(row.checkedInAt) !== formatDate(row.startsAt) &&
                ` · checked in ${formatDate(row.checkedInAt)}`}
            </p>
            <p className="text-gold-ink text-body-sm mt-2 font-extrabold tabular-nums">
              +{row.pointsEarned} ·{" "}
              {row.method === "manual" ? "Added by an officer" : "Scanned"}
            </p>
          </Link>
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
            <Skeleton className="h-4 w-48" />
          </TableCell>
          <TableCell className="py-4 pr-6">
            <Skeleton className="h-4 w-24" />
          </TableCell>
          <TableCell className="py-4 pr-6">
            <Skeleton className="ml-auto h-4 w-8" />
          </TableCell>
          <TableCell className="py-4">
            <Skeleton className="h-4 w-32" />
          </TableCell>
        </TableRow>
      ))}
    </>
  );
}

function GraduationYearEditor({
  memberId,
  displayName,
}: {
  memberId: string;
  displayName: string;
}) {
  const invalidate = useInvalidate();
  const years = useQuery(
    MemberService.method.graduationYears,
    { userIds: [memberId] },
    { select: graduationYears },
  );
  const saved = years.data?.[memberId] ?? null;
  const [text, setText] = useState<string | null>(null);
  const shown = text ?? (saved === null ? "" : String(saved));
  const year = shown.trim() === "" ? null : Number(shown.trim());
  const invalid =
    year !== null && !(Number.isInteger(year) && year >= 2000 && year <= 2100);

  const save = useMutation(MemberService.method.setGraduationYear, {
    onSuccess: async (_, variables) => {
      setText(null);
      toast.success(
        variables.graduationYear === undefined
          ? `Graduation year cleared for ${displayName}.`
          : `Graduation year saved for ${displayName}.`,
      );
      await invalidate(
        MemberService.method.graduationYears,
        AuditService.method.log,
      );
    },
  });

  return (
    <section className="border-navy-deep mt-12 border-t-2 pt-6">
      <h2 className="text-navy-deep text-body font-semibold">
        Graduation year
      </h2>
      <form
        className="mt-3 flex flex-wrap items-end gap-3"
        onSubmit={(event) => {
          event.preventDefault();
          // Unset clears it.
          if (!invalid)
            save.mutate({
              userId: memberId,
              graduationYear: year ?? undefined,
            });
        }}
      >
        <label className="grid gap-1">
          <span className="text-ink-muted text-body-sm">
            Class of, for {displayName}. Blank means unset.
          </span>
          <input
            name="graduationYear"
            inputMode="numeric"
            placeholder="2028"
            value={shown}
            aria-invalid={invalid}
            aria-describedby={invalid ? "graduation-year-problem" : undefined}
            onChange={(event) => setText(event.target.value)}
            className="border-navy-deep min-h-11 w-32 rounded-xl border-2 px-3 text-base tabular-nums"
          />
        </label>
        <Button
          type="submit"
          disabled={save.isPending || invalid || year === saved}
          className="min-h-11"
        >
          {save.isPending ? "Saving..." : "Save year"}
        </Button>
        {invalid && (
          <p
            id="graduation-year-problem"
            role="alert"
            className="text-destructive text-body-sm"
          >
            Enter a year from 2000 to 2100.
          </p>
        )}
        {save.error && (
          <p role="alert" className="text-destructive text-body-sm">
            {errorText(save.error)}
          </p>
        )}
      </form>
    </section>
  );
}

/** Super admins only, like the role control, and Go refuses anyone else. */
function RemoveMember({
  memberId,
  displayName,
}: {
  memberId: string;
  displayName: string;
}) {
  const invalidate = useInvalidate();
  const router = useRouter();
  const remove = useMutation(MemberService.method.remove, {
    onSuccess: async () => {
      // Leave first: this member's page is gone.
      router.replace("/portal/admin/members");
      toast.success(`Removed ${displayName}'s account.`);
      await dropCache(
        revalidateBoard,
        "The public board may take a moment to update.",
      );
      await invalidate(
        MemberService.method.list,
        MemberService.method.metrics,
        MemberService.method.handover,
        AuditService.method.log,
      );
    },
  });

  return (
    <div className="mt-4 grid gap-4">
      <RemovalTerms whose="their" />
      <RemoveAccountForm
        action={(form) => {
          const typed = form.get("confirm");
          remove.mutate({
            userId: memberId,
            confirm: typeof typed === "string" ? typed : "",
          });
        }}
        pending={remove.isPending}
        error={remove.error ? errorText(remove.error) : null}
        label={`Remove ${displayName}'s account`}
      />
    </div>
  );
}

function MemberSkeleton() {
  return (
    <div role="status" aria-busy="true">
      <span className="sr-only">Loading member...</span>
      <div className="flex items-start gap-5">
        <Skeleton className="size-14 shrink-0 rounded-full" />
        <div className="flex-1">
          <Skeleton className="h-9 w-2/3" />
          <Skeleton className="mt-3 h-4 w-56" />
        </div>
      </div>
      <div className="border-navy-deep mt-10 grid gap-8 border-y-2 py-8 sm:grid-cols-3">
        {[0, 1, 2].map((figure) => (
          <div key={figure}>
            <Skeleton className="h-3 w-24" />
            <Skeleton className="mt-3 h-7 w-20" />
          </div>
        ))}
      </div>
      <div className="mt-14">
        <Skeleton className="h-6 w-48" />
      </div>
      <div className="mt-6 hidden md:block">
        <HistoryTable>
          <SkeletonRows />
        </HistoryTable>
      </div>
    </div>
  );
}

export function MemberDetail({
  memberId,
  canManageRoles,
}: {
  memberId: string;
  canManageRoles: boolean;
}) {
  const invalidate = useInvalidate();
  const detail = useQuery(
    MemberService.method.byId,
    { id: memberId },
    { select: memberDetail },
  );
  const revoke = useMutation(MemberService.method.revokeSessions, {
    onSuccess: async ({ revoked }) => {
      toast.success(
        revoked === 0
          ? "They had no active sessions to sign out."
          : `Signed them out of ${revoked} ${revoked === 1 ? "session" : "sessions"}.`,
      );
      await invalidate(MemberService.method.byId);
    },
    onError: (error) => toast.error(errorText(error)),
  });

  if (detail.isPending) {
    return <MemberSkeleton />;
  }

  if (detail.error) {
    return isNotFound(detail.error) ? (
      <div role="status">
        <EmptyState
          title="Member not found."
          body="Nobody on the roster has this link. They may have been removed since it was shared."
        >
          <Button asChild className="min-h-11">
            <Link href="/portal/admin/members">Back to the roster</Link>
          </Button>
        </EmptyState>
      </div>
    ) : (
      <QueryError
        query={detail}
        variant="card"
        title="Could not load this member."
        className="border-navy-deep"
      />
    );
  }

  const { member, totalPoints, totalEvents, memberSince, history, resume } =
    detail.data;

  const displayName = member.name ?? member.email;
  const tier = tierFor(totalPoints);

  return (
    <div>
      <div className="grid gap-4 sm:flex sm:items-start sm:gap-5">
        <InitialDisc label={displayName} />

        <div className="@container min-w-0 flex-1">
          <h1
            className={cn(
              pageTitle,
              "text-[clamp(1.375rem,8cqi,3.5rem)] leading-[0.9]",
            )}
          >
            {displayName}
          </h1>
          <p className="text-ink-muted text-body mt-2 break-words">
            {member.email}
          </p>
          {memberSince && (
            <p className="text-ink-muted text-body-sm mt-1">
              Member since {formatMonth(memberSince)}
            </p>
          )}
          {resume && (
            <p className="text-ink-muted text-body-sm mt-2">
              Resume on file: {resume.fileName}
            </p>
          )}

          {/* Both pills read "Member" for a new member, so each says which it
              is rather than relying on colour to tell them apart. */}
          <div className="mt-3 flex flex-wrap items-center gap-2">
            <RoleBadge role={member.role} className="text-body-sm" />
            <Badge
              variant="outline"
              className="text-gold-ink border-gold-ink/40 text-body-sm font-semibold"
            >
              Rank {tier.level} · {tier.name}
            </Badge>
          </div>
          {tier.pointsToNext !== null && (
            <p className="text-ink-muted text-body-sm mt-2">
              <span className="text-navy-deep font-semibold tabular-nums">
                {tier.pointsToNext}
              </span>{" "}
              more to reach {tier.next}.
            </p>
          )}
          {resume && (
            <div className="mt-4 grid gap-2 sm:flex sm:flex-wrap">
              <Button
                asChild
                variant="outline"
                className="min-h-11 w-full sm:w-auto"
              >
                <a href={`/api/portal/admin/members/${member.id}/resume`}>
                  Download resume
                </a>
              </Button>
            </div>
          )}
        </div>
      </div>

      <dl className="mt-8 grid grid-cols-2 gap-3 sm:gap-4">
        <Figure label="All-time points" value={String(totalPoints)} />
        <Figure label="Events attended" value={String(totalEvents)} />
      </dl>

      <div className="mt-12">
        <p className={kicker}>Attendance</p>
        <h2 className="text-navy-deep text-h3 mt-2 font-extrabold tabular-nums">
          {totalEvents} {totalEvents === 1 ? "event" : "events"}
        </h2>
      </div>

      <div className="mt-6">
        {history.length > 0 ? (
          <>
            <HistoryCards rows={history} />
            <div className="hidden md:block">
              <div className="border-navy-deep overflow-hidden rounded-[1.125rem] border-2 bg-white">
                <HistoryTable>
                  <HistoryRows rows={history} />
                </HistoryTable>
              </div>
            </div>
            {history.length < totalEvents && (
              <p className="text-ink-muted text-body-sm mt-4">
                Showing the {history.length} most recent of {totalEvents}{" "}
                check-ins.
              </p>
            )}
          </>
        ) : (
          <EmptyState
            title="No check-ins yet."
            body="Every check-in at an event that is not archived shows up here, scanned or added by hand, with the points it earned."
          />
        )}
      </div>

      <GraduationYearEditor memberId={member.id} displayName={displayName} />

      {/* An officer has nothing to do on a super admin's access. */}
      {(canManageRoles || member.role !== "SUPER_ADMIN") && (
        <section className="border-navy-deep mt-12 border-t-2 pt-6">
          <h2 className="text-navy-deep text-body font-semibold">Access</h2>
          <div className="mt-3 grid gap-2 sm:flex sm:flex-wrap">
            {canManageRoles && (
              <RolePicker
                key={member.role}
                memberId={member.id}
                role={member.role}
                displayName={displayName}
              />
            )}
            {(canManageRoles || member.role !== "SUPER_ADMIN") && (
              <ConfirmDialog
                title={`Sign ${displayName} out everywhere?`}
                body="Every device they are signed in on is signed out. They can sign back in with Google."
                action="Revoke sessions"
                danger
                onConfirm={() => revoke.mutate({ userId: member.id })}
              >
                <Button
                  type="button"
                  variant="outline"
                  disabled={revoke.isPending}
                  className="min-h-11 w-full sm:w-auto"
                >
                  {revoke.isPending
                    ? "Revoking sessions..."
                    : "Revoke all sessions"}
                </Button>
              </ConfirmDialog>
            )}
          </div>
        </section>
      )}

      {canManageRoles && (
        <section className="border-navy-deep mt-12 border-t-2 pt-6">
          <h2 className="text-navy-deep text-body font-semibold">
            Remove account
          </h2>
          {member.role === "MEMBER" ? (
            <RemoveMember memberId={member.id} displayName={displayName} />
          ) : (
            <p className="text-ink-muted text-body-sm mt-3">
              Change their role to Member first, then their account can be
              removed.
            </p>
          )}
        </section>
      )}
    </div>
  );
}
