"use client";

import { useMutation, useQuery } from "@connectrpc/connect-query";
import type { UserRole } from "@buzz/auth/roles";
import Link from "next/link";
import { useState } from "react";

import { AuditService } from "@buzz/contract/gen/buzz/v1/audit_pb";
import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";

import { ConfirmDialog } from "~/app/portal/_components/confirm-dialog";
import { EmptyState } from "~/app/portal/_components/portal-ui";
import { RoleBadge } from "~/app/portal/_components/role-badge";
import { formatDate, formatMonth } from "~/app/portal/_lib/format";
import { roleLabel } from "~/app/portal/_lib/roles";
import { Eyebrow, InitialDisc } from "~/components/site";
import { Alert, AlertDescription, AlertTitle } from "~/components/ui/alert";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "~/components/ui/alert-dialog";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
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
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";
import { tierFor } from "~/data/portal";
import { cn } from "~/lib/utils";
import { errorText, isNotFound } from "~/rpc/errors";
import { useInvalidate } from "~/rpc/invalidate";
import {
  graduationYears,
  memberDetail,
  roleValue,
  type HistoryRow,
} from "~/rpc/shapes-a";

const columnHeading =
  "text-eyebrow tracking-caps text-ink-muted h-auto py-3 font-semibold uppercase";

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
    <div
      className={cn(
        "border-hairline bg-paper/80 flex flex-col rounded-xl border p-4 shadow-xs transition-all sm:p-5",
        className,
      )}
    >
      <Eyebrow
        as="dt"
        tone="muted"
        rule={false}
        className="text-ink-muted text-xs font-semibold tracking-wider uppercase"
      >
        {label}
      </Eyebrow>
      <dd className="font-display text-navy mt-3 text-2xl font-bold tracking-tight tabular-nums sm:text-3xl">
        {value}
      </dd>
    </div>
  );
}

function HistoryTable({ children }: { children: React.ReactNode }) {
  return (
    <Table label="Check-in history" className="min-w-[34rem] text-left">
      <TableCaption className="sr-only">Check-in history</TableCaption>
      <TableHeader className="bg-cream/40 border-hairline border-b">
        <TableRow className="border-hairline">
          <TableHead className={cn(columnHeading, "w-full pr-6 font-semibold")}>
            Event
          </TableHead>
          <TableHead className={cn(columnHeading, "pr-6 font-semibold")}>
            Date
          </TableHead>
          <TableHead
            className={cn(columnHeading, "pr-6 text-right font-semibold")}
          >
            Points
          </TableHead>
          <TableHead className={cn(columnHeading, "font-semibold")}>
            How
          </TableHead>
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
        <TableRow key={row.eventId} className="border-hairline align-top">
          <TableCell className="py-2 pr-6 whitespace-normal">
            <Link
              href={`/portal/admin/events/${row.eventId}`}
              className="text-navy inline-flex min-h-11 items-center font-semibold hover:underline"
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
              <span className="text-ink-muted/80 block">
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
            className="border-hairline block min-h-11 rounded-lg border px-4 py-4"
          >
            <p className="text-navy font-semibold">{row.title}</p>
            {row.location && (
              <p className="text-ink-muted text-body-sm mt-1">{row.location}</p>
            )}
            <p className="text-ink-muted text-body-sm mt-2 tabular-nums">
              {formatDate(row.startsAt)}
              {formatDate(row.checkedInAt) !== formatDate(row.startsAt) &&
                ` · checked in ${formatDate(row.checkedInAt)}`}
            </p>
            <p className="text-gold-ink text-body-sm mt-2 font-semibold tabular-nums">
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
        <TableRow key={index} className="border-hairline">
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

const ROLE_OPTIONS: { value: UserRole; label: string }[] = [
  { value: "MEMBER", label: "Member" },
  { value: "ADMIN", label: "Officer" },
  { value: "SUPER_ADMIN", label: "Super admin" },
];

function roleChangeBody(role: UserRole) {
  switch (role) {
    case "MEMBER":
      return "They lose officer tools the next time they load the portal.";
    case "SUPER_ADMIN":
      return "They keep every officer tool, and they will be able to change anyone's role.";
    case "ADMIN":
      return "They will see the officer tools the next time they load the portal.";
  }
}

/**
 * The roster's role control. Only mounted for a super admin — an officer never
 * sees it, and the procedure refuses them if they call it anyway.
 */
function RolePicker({
  role,
  displayName,
  pending,
  onChange,
}: {
  role: UserRole;
  displayName: string;
  pending: boolean;
  onChange: (role: UserRole) => void;
}) {
  const [next, setNext] = useState<UserRole | null>(null);

  return (
    <>
      <Select
        value={role}
        disabled={pending}
        onValueChange={(value) => {
          if (value !== role) setNext(value as UserRole);
        }}
      >
        <SelectTrigger
          aria-label={`Role for ${displayName}`}
          className="border-hairline h-auto min-h-11 w-44"
        >
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {ROLE_OPTIONS.map((option) => (
            <SelectItem key={option.value} value={option.value}>
              {option.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      <AlertDialog
        open={next !== null}
        onOpenChange={(open) => {
          if (!open && !pending) setNext(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              Change {displayName} to {next ? roleLabel(next) : "this role"}?
            </AlertDialogTitle>
            <AlertDialogDescription>
              {next ? roleChangeBody(next) : ""}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={pending}>Cancel</AlertDialogCancel>
            <AlertDialogAction
              disabled={pending || next === null}
              className={
                next === "MEMBER"
                  ? "bg-destructive hover:bg-destructive/90 text-white"
                  : undefined
              }
              onClick={(event) => {
                event.preventDefault();
                if (next) onChange(next);
              }}
            >
              {pending ? "Saving..." : "Change role"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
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
    onSuccess: async () => {
      setText(null);
      await invalidate(
        MemberService.method.graduationYears,
        AuditService.method.log,
      );
    },
  });

  return (
    <section className="border-hairline mt-12 border-t pt-6">
      <h2 className="text-navy text-body font-semibold">Graduation year</h2>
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
            onChange={(event) => setText(event.target.value)}
            className="border-hairline min-h-11 w-32 rounded-md border px-3 text-base tabular-nums"
          />
        </label>
        <Button
          type="submit"
          disabled={save.isPending || invalid || year === saved}
          className="bg-navy hover:bg-navy-deep min-h-11 rounded-md font-semibold text-white"
        >
          {save.isPending ? "Saving..." : "Save year"}
        </Button>
        {invalid && (
          <p role="alert" className="text-destructive text-body-sm">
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
      <div className="border-hairline mt-10 grid gap-8 border-y py-8 sm:grid-cols-3">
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
    {
      select: memberDetail,
      // A stale or hand-typed id is not a transient failure, so retrying it only
      // holds the skeleton on screen for several seconds before the same answer.
      retry: (failureCount, error) => !isNotFound(error) && failureCount < 2,
    },
  );
  const revoke = useMutation(MemberService.method.revokeSessions, {
    onSuccess: async () => {
      await invalidate(MemberService.method.byId);
    },
  });
  const setRole = useMutation(MemberService.method.setRole, {
    onSuccess: async () => {
      await invalidate(
        MemberService.method.byId,
        MemberService.method.list,
        MemberService.method.metrics,
      );
    },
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
          <Button
            asChild
            className="bg-navy hover:bg-navy-deep min-h-11 rounded-md font-semibold text-white"
          >
            <Link href="/portal/admin/members">Back to the roster</Link>
          </Button>
        </EmptyState>
      </div>
    ) : (
      <Alert variant="destructive" className="border-hairline">
        <AlertTitle>Could not load this member.</AlertTitle>
        <AlertDescription>{errorText(detail.error)}</AlertDescription>
      </Alert>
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

        <div className="min-w-0 flex-1">
          <h1 className="font-display text-navy text-h2 font-bold tracking-tight text-balance">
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
              <span className="text-navy font-semibold tabular-nums">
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
                className="border-hairline text-navy hover:bg-cream min-h-11 w-full rounded-md font-semibold sm:w-auto"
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
        <Eyebrow tone="gold">Attendance</Eyebrow>
        <h2 className="font-display text-navy text-h3 mt-2 font-bold tabular-nums">
          {totalEvents} {totalEvents === 1 ? "event" : "events"}
        </h2>
      </div>

      <div className="mt-6">
        {history.length > 0 ? (
          <>
            <HistoryCards rows={history} />
            <div className="hidden md:block">
              <div className="border-hairline bg-paper/50 overflow-hidden rounded-xl border shadow-xs">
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
            body="Every check-in at an event that is not archived lands here, scanned or added by hand, with the points it earned."
          />
        )}
      </div>

      <GraduationYearEditor memberId={member.id} displayName={displayName} />

      {/* An officer has nothing to do on a super admin's access. */}
      {(canManageRoles || member.role !== "SUPER_ADMIN") && (
        <section className="border-hairline mt-12 border-t pt-6">
          <h2 className="text-navy text-body font-semibold">Access</h2>
          <div className="mt-3 grid gap-2 sm:flex sm:flex-wrap">
            {canManageRoles && (
              <RolePicker
                key={member.role}
                role={member.role}
                displayName={displayName}
                pending={setRole.isPending}
                onChange={(role) =>
                  setRole.mutate({ userId: member.id, role: roleValue(role) })
                }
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
                  className="border-hairline text-navy hover:bg-cream min-h-11 w-full rounded-md font-semibold sm:w-auto"
                >
                  {revoke.isPending
                    ? "Revoking sessions..."
                    : revoke.isSuccess
                      ? revoke.data.revoked === 0
                        ? "No sessions to revoke"
                        : `Revoked ${revoke.data.revoked} session${revoke.data.revoked === 1 ? "" : "s"}`
                      : "Revoke all sessions"}
                </Button>
              </ConfirmDialog>
            )}
          </div>
          {setRole.error && (
            <p className="text-destructive text-body-sm mt-2">
              {errorText(setRole.error)}
            </p>
          )}
          {revoke.error && (
            <p className="text-destructive text-body-sm mt-2">
              {errorText(revoke.error)}
            </p>
          )}
        </section>
      )}
    </div>
  );
}
